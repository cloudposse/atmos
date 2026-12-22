package step

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/duration"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	httpDefaultTimeout = 30 * time.Second
	httpDialTimeout    = 10 * time.Second
	httpIdleTimeout    = 30 * time.Second
	httpRespHdrTimeout = 0 // No separate response-header timeout; the per-attempt context governs the whole request.

	contentTypeHeader = "Content-Type"
	contentTypeForm   = "application/x-www-form-urlencoded"
	contentTypeJSON   = "application/json"

	httpServerErrorMin = 500
	httpSuccessMin     = 200
	httpSuccessMax     = 299
)

// HTTP step result metadata keys.
const (
	metaStatusCode      = "status_code"
	metaStatus          = "status"
	metaResponseHeaders = "response_headers"
	metaDuration        = "duration"
	metaAttempts        = "attempts"
)

// httpMethods lists the HTTP verbs the http step accepts.
var httpMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodPost:    true,
	http.MethodPut:     true,
	http.MethodPatch:   true,
	http.MethodDelete:  true,
	http.MethodHead:    true,
	http.MethodOptions: true,
}

// HTTPHandler executes an HTTP request (GET, POST, and other verbs) with query, body,
// headers, timeouts, and retries. It composes with the step's `retry:` configuration.
type HTTPHandler struct {
	BaseHandler
}

func init() {
	// Registered as "http"; "webhook" is kept as an alias for the common
	// fire-a-notification use case.
	Register(&HTTPHandler{
		BaseHandler: NewBaseHandler("http", CategoryCommand, false, "webhook"),
	})
}

// httpRequest is the fully resolved request spec, rebuilt into an *http.Request on
// every attempt so the body reader is fresh for retries.
type httpRequest struct {
	method  string
	url     string
	headers map[string]string
	body    []byte
}

// httpExpect holds compiled success criteria.
type httpExpect struct {
	statuses  []int
	responses []*regexp.Regexp
}

// Validate checks the http step configuration before execution.
func (h *HTTPHandler) Validate(step *schema.WorkflowStep) error {
	defer perf.Track(nil, "step.HTTPHandler.Validate")()

	if strings.TrimSpace(step.URL) == "" {
		return errUtils.Build(errUtils.ErrHTTPStepURLRequired).
			WithContext("step", step.Name).
			WithHint("Set 'url' to the endpoint the http step should call").
			Err()
	}

	if step.Method != "" {
		method := strings.ToUpper(strings.TrimSpace(step.Method))
		if !httpMethods[method] {
			return errUtils.Build(errUtils.ErrHTTPStepInvalidMethod).
				WithContext("step", step.Name).
				WithContext("method", step.Method).
				WithHintf("Use one of: %s", strings.Join(sortedMethods(), ", ")).
				Err()
		}
	}

	if step.Body != "" && len(step.Form) > 0 {
		return errUtils.Build(errUtils.ErrHTTPStepBodyFormConflict).
			WithContext("step", step.Name).
			WithHint("Set 'body' for a raw payload OR 'form' for key-value params, not both").
			Err()
	}

	if step.Expect.HasCommandCriteria() {
		return errUtils.Build(errUtils.ErrExpectFieldUnsupported).
			WithExplanation("`expect.stdout`, `expect.stderr`, and `expect.output` apply to commands; an http step matches `expect.status` and `expect.response`.").
			WithContext("step", step.Name).
			WithHint("Use `expect.response` to match the response body, or use a shell step to match command output").
			Err()
	}

	if err := validateHTTPResponseFile(step); err != nil {
		return err
	}

	if step.Expect != nil {
		for _, pattern := range step.Expect.Response {
			if _, err := regexp.Compile(stripRegexSlashes(pattern)); err != nil {
				return errUtils.Build(errUtils.ErrHTTPStepInvalidExpectPattern).
					WithCause(err).
					WithContext("step", step.Name).
					WithContext("pattern", pattern).
					WithHint("Provide a valid regular expression, optionally wrapped in /.../").
					Err()
			}
		}
	}

	return nil
}

// httpPlan is the resolved configuration of one http step execution.
type httpPlan struct {
	signer     *s3ReadSigner
	req        *httpRequest
	expect     *httpExpect
	perAttempt time.Duration
	sink       *httpResponseFile
	limit      int64
}

// httpOutcome is what the retry loop produced: the last attempt's result and error.
type httpOutcome struct {
	result   *StepResult
	err      error
	attempts int
	duration time.Duration
}

// Execute performs the HTTP request, applying per-attempt timeouts and retry.
func (h *HTTPHandler) Execute(ctx context.Context, step *schema.WorkflowStep, vars *Variables) (*StepResult, error) {
	defer perf.Track(nil, "step.HTTPHandler.Execute")()

	plan, err := h.prepareHTTP(step, vars)
	if err != nil {
		return nil, err
	}

	outcome := runHTTPAttempts(ctx, step, plan)
	if outcome.err != nil {
		// A rejected S3 response can contain object data. Never attach it to diagnostics.
		if plan.signer != nil {
			return nil, errUtils.ErrHTTPStepRequestFailed
		}
		if !httpCheckEnabled(step) && ctx.Err() == nil {
			if probe := httpProbeResult(outcome); probe != nil {
				return probe, nil
			}
		}
		return outcome.result, buildHTTPError(step, plan.req, outcome.err, outcome.attempts)
	}

	if outcome.result != nil && plan.signer == nil && step.Output != "none" {
		vars.UI().Infof(
			"Webhook %q sent %s request to %s and received HTTP %v",
			step.Name,
			plan.req.method,
			sanitizeHTTPDestination(plan.req.url),
			outcome.result.Metadata[metaStatusCode],
		)
	}

	return outcome.result, nil
}

// prepareHTTP resolves the request, success criteria, timeout, and response file.
func (h *HTTPHandler) prepareHTTP(step *schema.WorkflowStep, vars *Variables) (*httpPlan, error) {
	req, err := buildHTTPRequest(step, vars)
	if err != nil {
		return nil, err
	}

	signer, err := prepareS3Read(step, req, vars)
	if err != nil {
		return nil, err
	}
	expect, err := compileHTTPExpect(step.Expect)
	if err != nil {
		return nil, err
	}

	perAttempt, err := resolveHTTPTimeout(step, vars)
	if err != nil {
		return nil, err
	}

	sink, err := h.prepareHTTPResponseFile(step, vars)
	if err != nil {
		return nil, err
	}

	return &httpPlan{signer: signer, req: req, expect: expect, perAttempt: perAttempt, sink: sink, limit: httpMaxResponseBodyBytes}, nil
}

// runHTTPAttempts runs the request under the step's retry policy.
func runHTTPAttempts(ctx context.Context, step *schema.WorkflowStep, plan *httpPlan) httpOutcome {
	client := newHTTPClient()
	if step.FollowRedirects != nil && !*step.FollowRedirects {
		// Return the original response so expect.status can check it directly.
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}

	var outcome httpOutcome
	start := time.Now()

	doRequest := func() error {
		outcome.attempts++
		attemptCtx, cancel := context.WithTimeout(ctx, plan.perAttempt)
		defer cancel()

		log.Debug("Executing http step", "step", step.Name, "method", plan.req.method, "url", plan.req.url, "attempt", outcome.attempts)

		result, reqErr := performHTTPRequest(attemptCtx, client, plan)
		if result != nil {
			outcome.result = result
		}
		return reqErr
	}

	outcome.err = retry.WithPredicate(ctx, step.Retry, doRequest, shouldRetryHTTP(step.Retry, plan.expect, plan.req.method))
	outcome.duration = time.Since(start)

	if outcome.result != nil {
		outcome.result.WithMetadata(metaAttempts, outcome.attempts).
			WithMetadata(metaDuration, outcome.duration.String())
	}
	return outcome
}

// performHTTPRequest executes a single attempt and evaluates success criteria. The body is held in
// memory up to plan.limit, or streamed to plan.sink when the step sets `response_file`.
func performHTTPRequest(ctx context.Context, client *http.Client, plan *httpPlan) (*StepResult, error) {
	req := plan.req
	var bodyReader io.Reader
	if len(req.body) > 0 {
		bodyReader = bytes.NewReader(req.body)
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.method, req.url, bodyReader)
	if err != nil {
		return nil, &httpError{transport: true, cause: err}
	}
	for key, value := range req.headers {
		httpReq.Header.Set(key, value)
	}

	if plan.signer != nil {
		if err := plan.signer.Sign(ctx, httpReq); err != nil {
			return nil, errUtils.ErrHTTPStepRequestFailed
		}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, &httpError{transport: true, cause: err}
	}
	defer resp.Body.Close()
	if plan.signer != nil && resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		return nil, errUtils.ErrHTTPStepRequestFailed
	}

	if plan.sink != nil {
		return streamHTTPResponse(resp, plan.expect, plan.sink)
	}
	return bufferHTTPResponse(resp, plan.expect, plan.limit)
}

// check returns the reason a response failed the success criteria, or reasonNone on success.
func (e *httpExpect) check(statusCode int, body string) failureReason {
	if reason := e.checkStatus(statusCode); reason != reasonNone {
		return reason
	}

	if len(e.responses) > 0 {
		for _, re := range e.responses {
			if re.MatchString(body) {
				return reasonNone
			}
		}
		return reasonResponse
	}

	return reasonNone
}

// checkStatus returns reasonStatus when the status is not accepted: one of expect.status, or 2xx.
func (e *httpExpect) checkStatus(statusCode int) failureReason {
	statusOK := statusCode >= httpSuccessMin && statusCode <= httpSuccessMax
	if len(e.statuses) > 0 {
		statusOK = false
		for _, want := range e.statuses {
			if statusCode == want {
				statusOK = true
				break
			}
		}
	}
	if !statusOK {
		return reasonStatus
	}
	return reasonNone
}

// shouldRetryHTTP builds the retry predicate: retry on transport errors, 5xx, 429,
// anything matching the configured retry.conditions regexes, and -- when the
// step declared its own `expect:` -- safe-method responses that fail it.
// The last rule is what makes an `http` step with `expect` and `retry` a poller:
// a readiness endpoint that returns 404 or an unexpected body while warming up is
// retried until it satisfies the expectation or `max_attempts` runs out. Without
// an explicit `expect`, a 4xx still fails fast. Write methods do not gain
// automatic expectation retries: a successful response may already represent
// a completed write, even if its status or body differs from the expectation.
func shouldRetryHTTP(cfg *schema.RetryConfig, expect *httpExpect, method string) func(error) bool {
	safeMethod := isHTTPPollingMethod(method)
	return func(err error) bool {
		var httpErr *httpError
		if !errors.As(err, &httpErr) {
			return false
		}
		if httpErr.transport {
			return true
		}
		switch httpErr.reason {
		case reasonTooLarge:
			// The same endpoint returns the same body again; only response_file helps.
			return false
		case reasonChecksum:
			// A corrupted or truncated download is polled like an expectation failure.
			return safeMethod
		}
		if httpErr.statusCode >= httpServerErrorMin || httpErr.statusCode == http.StatusTooManyRequests {
			return true
		}
		if safeMethod && expect.explicit() && (httpErr.reason == reasonStatus || httpErr.reason == reasonResponse) {
			return true
		}
		return matchesRetryConditions(cfg, httpErr)
	}
}

// isHTTPPollingMethod identifies supported methods whose expectation failures
// can be polled without repeating a write.
func isHTTPPollingMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// explicit reports whether the step declared success criteria of its own
// (`expect.status` or `expect.response`), as opposed to the implicit 2xx default.
func (e *httpExpect) explicit() bool {
	return e != nil && (len(e.statuses) > 0 || len(e.responses) > 0)
}

// compileHTTPExpect compiles the success criteria. Patterns are validated in Validate,
// so a compile error here is unexpected but still surfaced.
func compileHTTPExpect(expect *schema.Expect) (*httpExpect, error) {
	compiled := &httpExpect{}
	if expect == nil {
		return compiled, nil
	}
	compiled.statuses = expect.Status
	for _, pattern := range expect.Response {
		re, err := regexp.Compile(stripRegexSlashes(pattern))
		if err != nil {
			return nil, errUtils.Build(errUtils.ErrHTTPStepInvalidExpectPattern).
				WithCause(err).
				WithContext("pattern", pattern).
				Err()
		}
		compiled.responses = append(compiled.responses, re)
	}
	return compiled, nil
}

// resolveHTTPTimeout resolves the per-attempt timeout from the step's timeout field.
func resolveHTTPTimeout(step *schema.WorkflowStep, vars *Variables) (time.Duration, error) {
	if step.Timeout == "" {
		return httpDefaultTimeout, nil
	}
	resolved, err := vars.Resolve(step.Timeout)
	if err != nil {
		return 0, errUtils.Build(errUtils.ErrTemplateEvaluation).
			WithCause(err).
			WithContext("step", step.Name).
			WithContext("field", "timeout").
			Err()
	}
	parsed, err := duration.ParseNonNegative(resolved)
	if err != nil {
		return 0, errUtils.Build(errUtils.ErrInvalidDuration).
			WithCause(err).
			WithContext("step", step.Name).
			WithContext("value", resolved).
			Err()
	}
	return parsed, nil
}

// newHTTPClient builds an HTTP client with hardened transport timeouts. The
// per-request deadline is enforced via context, so the client itself has no overall
// Timeout (which would otherwise race the context).
func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout: httpDialTimeout,
			}).DialContext,
			IdleConnTimeout:       httpIdleTimeout,
			ResponseHeaderTimeout: httpRespHdrTimeout,
		},
	}
}

// resolveField resolves a single templated field, wrapping template errors consistently.
func resolveField(vars *Variables, stepName, field, value string) (string, error) {
	resolved, err := vars.Resolve(value)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrTemplateEvaluation).
			WithCause(err).
			WithContext("step", stepName).
			WithContext("field", field).
			Err()
	}
	return resolved, nil
}

// findHeader returns the value of a header by canonical name, case-insensitively.
func findHeader(headers map[string]string, name string) string {
	canonical := http.CanonicalHeaderKey(name)
	for key, value := range headers {
		if http.CanonicalHeaderKey(key) == canonical {
			return value
		}
	}
	return ""
}

// flattenHeaders converts response headers into a single-valued map for step metadata.
func flattenHeaders(header http.Header) map[string]string {
	flat := make(map[string]string, len(header))
	for key, values := range header {
		flat[key] = strings.Join(values, ", ")
	}
	return flat
}

// stripRegexSlashes removes surrounding /.../ delimiters from a pattern, if present.
func stripRegexSlashes(pattern string) string {
	if len(pattern) >= 2 && strings.HasPrefix(pattern, "/") && strings.HasSuffix(pattern, "/") {
		return pattern[1 : len(pattern)-1]
	}
	return pattern
}

// sortedMethods returns the accepted HTTP methods in a stable order for error hints.
func sortedMethods() []string {
	methods := make([]string, 0, len(httpMethods))
	for method := range httpMethods {
		methods = append(methods, method)
	}
	sort.Strings(methods)
	return methods
}
