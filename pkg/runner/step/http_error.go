package step

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// failureReason distinguishes why a response was rejected, to pick the right error.
type failureReason int

const (
	reasonNone failureReason = iota
	reasonStatus
	reasonResponse
	reasonTooLarge
	reasonChecksum
)

// httpError carries the outcome of a single attempt so the retry predicate and
// the final error builder can classify it.
type httpError struct {
	transport  bool // True when no response was received (network/transport failure).
	statusCode int
	status     string
	body       string
	reason     failureReason
	cause      error
	limit      int64  // In-memory body limit, for reasonTooLarge.
	expected   string // Expected checksum, for reasonChecksum.
	actual     string // Actual checksum, for reasonChecksum.
}

func (e *httpError) Error() string { //nolint:lintroller // Trivial error-interface method; perf.Track overhead is unwarranted.
	switch {
	case e.transport:
		return fmt.Sprintf("http transport error: %v", e.cause)
	case e.reason == reasonTooLarge:
		return fmt.Sprintf("http response body exceeds the %d-byte in-memory limit", e.limit)
	case e.reason == reasonChecksum:
		return fmt.Sprintf("http response checksum mismatch: expected %s, got %s", e.expected, e.actual)
	}
	return fmt.Sprintf("http request returned %s", e.status)
}

func (e *httpError) Unwrap() error { //nolint:lintroller // Trivial error-interface method; perf.Track overhead is unwarranted.
	return e.cause
}

// expectedStatusText renders the statuses the step expects, for error messages.
func expectedStatusText(step *schema.WorkflowStep) string {
	if step.Expect != nil && len(step.Expect.Status) > 0 {
		parts := make([]string, 0, len(step.Expect.Status))
		for _, code := range step.Expect.Status {
			parts = append(parts, strconv.Itoa(code))
		}
		return strings.Join(parts, ", ")
	}
	return "2xx"
}

// matchesRetryConditions reports whether the response matches any retry.conditions regex.
// The patterns are matched against "<status-code> <body>".
func matchesRetryConditions(cfg *schema.RetryConfig, httpErr *httpError) bool {
	if cfg == nil || len(cfg.Conditions) == 0 {
		return false
	}
	text := strconv.Itoa(httpErr.statusCode) + " " + httpErr.body
	for _, condition := range cfg.Conditions {
		re, err := regexp.Compile(condition)
		if err != nil {
			continue
		}
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// buildHTTPError converts the retry loop's final error into a user-facing error
// that states what the endpoint actually returned and how many attempts were made.
func buildHTTPError(step *schema.WorkflowStep, req *httpRequest, retryErr error, attempts int) error {
	var httpErr *httpError
	if !errors.As(retryErr, &httpErr) {
		return retryErr
	}

	if httpErr.transport {
		return errUtils.Build(errUtils.ErrHTTPStepRequestFailed).
			WithCause(httpErr.cause).
			WithExplanationf("No response was received after %d attempt(s).", attempts).
			WithContext("step", step.Name).
			WithContext("url", sanitizeHTTPDestination(req.url)).
			WithContext("attempts", strconv.Itoa(attempts)).
			WithHint("Verify the URL is reachable and the timeout is large enough").
			Err()
	}

	switch httpErr.reason {
	case reasonTooLarge:
		return errUtils.Build(errUtils.ErrHTTPStepResponseTooLarge).
			WithExplanationf("The response from %s exceeded the %s in-memory limit.", sanitizeHTTPDestination(req.url), formatByteLimit(httpErr.limit)).
			WithContext("step", step.Name).
			WithContext("url", sanitizeHTTPDestination(req.url)).
			WithContext("status", httpErr.status).
			WithContext("limit_bytes", strconv.FormatInt(httpErr.limit, 10)).
			WithHint("Set `response_file` to stream large responses to disk").
			Err()
	case reasonChecksum:
		return errUtils.Build(errUtils.ErrHTTPStepChecksumMismatch).
			WithExplanationf("The response from %s did not match the expected checksum after %d attempt(s).", sanitizeHTTPDestination(req.url), attempts).
			WithContext("step", step.Name).
			WithContext("url", sanitizeHTTPDestination(req.url)).
			WithContext("expected", httpErr.expected).
			WithContext("actual", httpErr.actual).
			WithContext("attempts", strconv.Itoa(attempts)).
			WithHint("Verify `checksum` against the published digest; GET, HEAD, and OPTIONS retry a mismatch when the step sets `retry`").
			Err()
	}

	if httpErr.reason == reasonResponse {
		return errUtils.Build(errUtils.ErrHTTPStepUnexpectedResponse).
			WithExplanationf("The endpoint returned %s, but the body did not match expect.response after %d attempt(s).", httpErr.status, attempts).
			WithContext("step", step.Name).
			WithContext("url", sanitizeHTTPDestination(req.url)).
			WithContext("status", httpErr.status).
			WithContext("attempts", strconv.Itoa(attempts)).
			WithHint("Adjust 'expect.response' or fix the endpoint so the body matches; GET, HEAD, and OPTIONS can poll with a retry policy").
			Err()
	}

	return errUtils.Build(errUtils.ErrHTTPStepUnexpectedStatus).
		WithExplanationf("The endpoint returned %s after %d attempt(s); expected status %s.", httpErr.status, attempts, expectedStatusText(step)).
		WithContext("step", step.Name).
		WithContext("url", sanitizeHTTPDestination(req.url)).
		WithContext("status", httpErr.status).
		WithContext("attempts", strconv.Itoa(attempts)).
		WithHint("Set 'expect.status' to the codes the endpoint returns; GET, HEAD, and OPTIONS can poll with a retry policy").
		Err()
}

// formatByteLimit renders a byte limit in MiB when it is a whole number of MiB.
func formatByteLimit(limit int64) string {
	const mebibyte = 1 << 20
	if limit >= mebibyte && limit%mebibyte == 0 {
		return fmt.Sprintf("%d MiB", limit/mebibyte)
	}
	return fmt.Sprintf("%d bytes", limit)
}

func sanitizeHTTPDestination(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return rawURL
	}
	return parsed.Host
}
