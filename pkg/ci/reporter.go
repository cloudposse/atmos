package ci

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci/internal/provider"
	"github.com/cloudposse/atmos/pkg/ci/templates"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/viperguard"
)

//go:generate mockgen -typed -destination=mock_reporter_test.go -package=ci github.com/cloudposse/atmos/pkg/ci Reporter

// logKeyOperation is the structured log key naming the reporter operation a debug message is about.
const logKeyOperation = "operation"

// Feature names the configuration key that gates a reporting surface.
type Feature string

const (
	// FeatureSummary gates the job step summary.
	FeatureSummary Feature = "ci.summary.enabled"
	// FeatureOutput gates CI outputs, and also env and path exports.
	FeatureOutput Feature = "ci.output.enabled"
	// FeatureAnnotations gates line-anchored annotations.
	FeatureAnnotations Feature = "ci.annotations.enabled"
	// FeatureResults gates SARIF uploads.
	FeatureResults Feature = "ci.results.enabled"
	// FeatureChecks gates commit statuses and check runs.
	FeatureChecks Feature = "ci.checks.enabled"
	// FeatureComments gates PR/MR comments.
	FeatureComments Feature = "ci.comments.enabled"
	// FeatureGroups gates collapsible log groups.
	FeatureGroups Feature = "ci.groups.mode"
	// FeatureEnabled is the CI master switch.
	FeatureEnabled Feature = "ci.enabled"
	// FeatureForkGate is the fork-execution safety gate for elevated events.
	FeatureForkGate Feature = "ci.allow_unsafe_fork_execution"
)

// Receipt describes where a report landed.
type Receipt struct {
	// Provider is the name of the provider that handled the call.
	Provider string
	// Local is true when the local fallback (generic) rendered the report rather than a detected provider.
	Local bool
	// Gate is set when a detected provider was skipped because this switch is off.
	Gate Feature
	// OutputUnavailable is set when the active CI provider has no output destination.
	OutputUnavailable bool
	// Comment is set by Comment.
	Comment *Comment
	// Check is set by Check and UpdateCheck.
	Check *CheckRun
}

// Gated reports whether a detected provider was skipped because a switch is off, so the write was
// rendered locally instead. Gate names the switch.
func (r Receipt) Gated() bool {
	defer perf.Track(nil, "ci.Receipt.Gated")()

	return r.Gate != ""
}

// CommentRequest describes a PR/MR comment to post.
type CommentRequest struct {
	// Body is the comment markdown.
	Body string
	// Key is the marker key that finds the comment again on later runs. Empty means no marker: the
	// comment is always created, and behavior=update is rejected with ErrCICommentKeyRequired.
	Key string
	// Behavior is create, update, or upsert. Empty means upsert.
	Behavior CommentBehavior
	// PR is the pull request number. Zero means the current PR from Context.
	PR int
	// Target selects where the comment lands: auto, pr, or commit. Empty means auto, which posts to the
	// pull request when one is known and otherwise to the run's commit.
	Target CommentTarget
}

// CheckRequest describes a commit status or check run to create or update.
type CheckRequest struct {
	// Name is the check run name.
	Name string
	// ID is the identifier of the check being updated, as returned in Receipt.Check by Check. UpdateCheck
	// passes it to the provider when non-zero. Providers that correlate by Name ignore it.
	ID int64
	// State is the check run state. Empty means pending.
	State CheckRunState
	// Description is the provider title or status description.
	Description string
	// URL is the details URL. Empty means the run URL from Context.
	URL string
}

// Reporter is the surface scripts and step handlers use to report into CI. Every write
// honors the same configuration switches as native reporting and always has a local
// rendering, so callers never need to know whether a CI provider was detected.
type Reporter interface {
	// Context returns CI run metadata from the detected provider, or the local fallback.
	Context() (*Context, error)
	// Base resolves the base commit for affected detection.
	Base() (*BaseResolution, error)
	// Summary appends markdown to the job summary.
	Summary(markdown string) (Receipt, error)
	// RenderSummary renders the template name with data. The name is required.
	RenderSummary(name string, data any) (string, error)
	// Output writes a CI output variable.
	Output(key, value string) (Receipt, error)
	// Env exports an environment variable to later steps of the same job.
	Env(key, value string) (Receipt, error)
	// Path prepends a directory to PATH for later steps of the same job.
	Path(dir string) (Receipt, error)
	// Mask redacts a value in Atmos output and in the provider's logs.
	Mask(value string) (Receipt, error)
	// Annotate renders a line-anchored annotation.
	Annotate(annotation Annotation) (Receipt, error)
	// Comment posts or updates a PR/MR comment.
	Comment(ctx context.Context, req CommentRequest) (Receipt, error)
	// RenderComment renders the template name with data. The name is required.
	RenderComment(name string, data any) (string, error)
	// Check creates a commit status or check run.
	Check(ctx context.Context, req CheckRequest) (Receipt, error)
	// UpdateCheck updates a commit status or check run.
	UpdateCheck(ctx context.Context, req CheckRequest) (Receipt, error)
	// Group opens a collapsible log group. The returned function closes it.
	Group(title string) (end func(), receipt Receipt, err error)
	// SARIF uploads a SARIF report to the provider's findings store.
	SARIF(ctx context.Context, report SARIFReport) (Receipt, error)
	// WithOutput returns a Reporter whose local renderings go to w.
	WithOutput(w io.Writer) Reporter
}

// reporterState is shared between a Reporter and the copies WithOutput returns.
type reporterState struct {
	ctxOnce sync.Once
	ctx     *Context
	ctxErr  error
}

type reporter struct {
	cfg      *schema.AtmosConfiguration
	detected provider.Provider
	fallback provider.Provider
	// forced is true when detected is the generic provider standing in for a CI platform that was
	// not detected, because CI mode was forced (--ci, ATMOS_CI, or CI). Gates apply, and the reporter
	// is not in the pure-local mode.
	forced bool
	out    io.Writer
	state  *reporterState
}

// NewReporter returns a Reporter bound to the provider detected in the current environment, with
// the generic provider as the local fallback.
//
// When no provider is detected but CI mode is forced (--ci, ATMOS_CI, or CI is truthy), the generic
// provider is treated as the detected one: the configuration gates apply, the context reports the
// generic provider with local false, and the ATMOS_CI_* variables supply the run metadata and output
// files. With neither a detected provider nor forced CI mode, every write renders locally.
func NewReporter(cfg *schema.AtmosConfiguration) Reporter {
	defer perf.Track(cfg, "ci.NewReporter")()

	fallback, err := Get(GenericProviderName)
	if err != nil {
		log.Debug("CI reporter has no local fallback provider", "error", err)
		fallback = nil
	}
	detected := Detect()
	if !ModeEnabled(nil) {
		detected = nil
	}
	forced := false
	if detected == nil && fallback != nil && forcedCIMode() {
		detected, forced = fallback, true
		log.Debug("CI mode is forced and no CI provider is detected, using the generic provider")
	}
	return &reporter{
		cfg:      cfg,
		detected: detected,
		fallback: fallback,
		forced:   forced,
		state:    &reporterState{},
	}
}

// NewReporterForProvider returns a Reporter bound to p as its detected provider, for callers that
// already resolved the provider and the run context, such as the native CI plugins. The ciCtx
// argument may be nil, in which case the context is read from p on first use. The generic provider
// is the local fallback.
func NewReporterForProvider(cfg *schema.AtmosConfiguration, p provider.Provider, ciCtx *Context) Reporter {
	defer perf.Track(cfg, "ci.NewReporterForProvider")()

	fallback, err := Get(GenericProviderName)
	if err != nil {
		log.Debug("CI reporter has no local fallback provider", "error", err)
		fallback = nil
	}
	state := &reporterState{}
	if ciCtx != nil {
		state.ctx = ciCtx
		state.ctxOnce.Do(func() {})
	}
	return &reporter{
		cfg:      cfg,
		detected: p,
		fallback: fallback,
		forced:   p != nil && p.Name() == GenericProviderName,
		state:    state,
	}
}

// forcedCIMode reports whether CI mode was forced by the --ci flag or by ATMOS_CI / CI.
func forcedCIMode() bool {
	return ResolveMode(viperguard.GetBool("ci") || envEnabled("ATMOS_CI") || envEnabled("CI"))
}

// envEnabled reports whether the environment variable holds a truthy value: set, and not false, 0, or no.
func envEnabled(key string) bool {
	// ATMOS_CI and CI are standard CI environment variables read for CI auto-detection.
	value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return value != "" && value != "false" && value != "0" && value != "no"
}

// local returns the fallback provider bound to the reporter's output writer when possible.
func (r *reporter) local() provider.Provider {
	if r.fallback == nil {
		return nil
	}
	if r.out != nil {
		if binder, ok := r.fallback.(provider.OutputBinder); ok {
			return binder.BindOutput(r.out)
		}
	}
	return r.fallback
}

// active returns the detected provider, bound to the reporter's output writer when it is the generic
// stand-in for a forced CI mode, so its renderings go where the caller asked.
func (r *reporter) active() provider.Provider {
	if r.detected == nil {
		return nil
	}
	if r.forced && r.out != nil {
		if binder, ok := r.detected.(provider.OutputBinder); ok {
			return binder.BindOutput(r.out)
		}
	}
	return r.detected
}

// localReceipt builds a receipt for the local fallback.
func (r *reporter) localReceipt(l provider.Provider, gate Feature) Receipt {
	rc := Receipt{Local: true, Gate: gate}
	if l != nil {
		rc.Provider = l.Name()
	}
	return rc
}

// gateFor names the switch to report when a detected provider is skipped for f. When the master
// switch is off every per-feature switch reads off too, so the master switch is the one to name.
func (r *reporter) gateFor(f Feature) Feature {
	if !Enabled(r.cfg) {
		return FeatureEnabled
	}
	return f
}

// target picks the provider that handles a write gated by f. It returns a nil provider
// when nothing can render the write.
func (r *reporter) target(f Feature, enabled func(*schema.AtmosConfiguration) bool) (provider.Provider, Receipt) {
	if r.detected == nil {
		l := r.local()
		return l, r.localReceipt(l, "")
	}
	if !enabled(r.cfg) {
		l := r.local()
		return l, r.localReceipt(l, r.gateFor(f))
	}
	return r.active(), Receipt{Provider: r.detected.Name()}
}

// forkHeld reports whether a write that publishes to the repository must be held: the run is an
// elevated event (pull_request_target, workflow_run) for a fork pull request and
// ci.allow_unsafe_fork_execution is not set.
func (r *reporter) forkHeld(ciCtx *Context) bool {
	if ciCtx == nil || !ciCtx.ElevatedEvent || ciCtx.PullRequest == nil || !ciCtx.PullRequest.Fork {
		return false
	}
	return r.cfg == nil || !r.cfg.CI.AllowUnsafeForkExecution
}

// routeTo resolves the provider for a write gated by f that needs the optional capability T,
// falling back to the local provider when the chosen one lacks it. Writes with forkGated set are
// also held for fork pull requests under elevated events.
func routeTo[T any](r *reporter, f Feature, enabled func(*schema.AtmosConfiguration) bool, forkGated bool, op string) (T, Receipt, bool) {
	var zero T
	p, rc := r.target(f, enabled)
	if p == nil {
		return zero, rc, false
	}
	if forkGated && !rc.Local && r.heldForFork(op) {
		p = r.local()
		rc = r.localReceipt(p, FeatureForkGate)
		if p == nil {
			return zero, rc, false
		}
	}
	if c, ok := p.(T); ok {
		return c, rc, true
	}
	if !rc.Local {
		if l := r.local(); l != nil {
			if c, ok := l.(T); ok {
				log.Debug("CI provider lacks capability, using local rendering", logKeyOperation, op, "provider", p.Name())
				return c, r.localReceipt(l, rc.Gate), true
			}
		}
	}
	log.Debug("No CI provider supports operation", logKeyOperation, op, "provider", p.Name())
	return zero, rc, false
}

// heldForFork resolves the run context and reports whether the write is held for a fork pull
// request. An unreadable context cannot prove the run safe, so it holds the write.
func (r *reporter) heldForFork(op string) bool {
	ciCtx, err := r.Context()
	if err != nil {
		log.Debug("CI context unavailable, holding the write", logKeyOperation, op, "error", err)
		return true
	}
	if r.forkHeld(ciCtx) {
		log.Debug("Skipping CI write for a fork pull request on an elevated event without ci.allow_unsafe_fork_execution", logKeyOperation, op)
		return true
	}
	return false
}

// wrapErr wraps err with sentinel unless it already carries it.
func wrapErr(sentinel, err error) error {
	if err == nil || errors.Is(err, sentinel) {
		return err
	}
	return fmt.Errorf("%w: %w", sentinel, err)
}

func (r *reporter) Context() (*Context, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Context")()

	r.state.ctxOnce.Do(func() {
		p := r.active()
		if p == nil {
			p = r.fallback
		}
		if p == nil {
			r.state.ctxErr = errUtils.ErrCIProviderNotDetected
			return
		}
		r.state.ctx, r.state.ctxErr = p.Context()
	})
	return r.state.ctx, r.state.ctxErr
}

func (r *reporter) Base() (*BaseResolution, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Base")()

	p := r.active()
	if p == nil {
		p = r.fallback
	}
	if p == nil {
		return nil, errUtils.ErrCIProviderNotDetected
	}
	// Trust the GitHub Actions workspace before the provider runs git. Mirrors the describe
	// affected path and is gated by ci.enabled because it mutates the runner's git config.
	if r.detected != nil && Enabled(r.cfg) {
		if err := atmosgit.EnsureGitSafeDirectory(); err != nil {
			log.Warn("Failed to configure git safe.directory for GitHub Actions workspace", "error", err)
		}
	}
	return p.ResolveBase()
}

func (r *reporter) Summary(markdown string) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Summary")()

	return r.write(FeatureSummary, SummaryEnabled, errUtils.ErrCISummaryWriteFailed, func(w provider.OutputWriter) error {
		return w.WriteSummary(markdown)
	})
}

func (r *reporter) RenderSummary(name string, data any) (string, error) {
	defer perf.Track(r.cfg, "ci.Reporter.RenderSummary")()

	if name == "" {
		return "", errUtils.Build(errUtils.ErrCITemplateNotFound).
			WithExplanation("a template name is required").
			Err()
	}
	return templates.RenderReport(r.cfg, name, data)
}

func (r *reporter) RenderComment(name string, data any) (string, error) {
	defer perf.Track(r.cfg, "ci.Reporter.RenderComment")()

	if name == "" {
		return "", errUtils.Build(errUtils.ErrCITemplateNotFound).
			WithExplanation("a template name is required").
			Err()
	}
	return templates.RenderReport(r.cfg, name, data)
}

func (r *reporter) Output(key, value string) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Output")()

	p, receipt := r.target(FeatureOutput, OutputEnabled)
	if p == nil {
		receipt.OutputUnavailable = !receipt.Local
		return receipt, nil
	}
	writer := p.OutputWriter()
	switch w := writer.(type) {
	case nil, *provider.NoopOutputWriter:
		receipt.OutputUnavailable = !receipt.Local
		return receipt, nil
	case *provider.FileOutputWriter:
		receipt.OutputUnavailable = !receipt.Local && w.OutputPath == ""
	}
	return receipt, wrapErr(errUtils.ErrCIOutputWriteFailed, writer.WriteOutput(key, value))
}

// write sends a write through the provider's OutputWriter.
func (r *reporter) write(f Feature, enabled func(*schema.AtmosConfiguration) bool, sentinel error, fn func(provider.OutputWriter) error) (Receipt, error) {
	p, rc := r.target(f, enabled)
	if p == nil {
		return rc, nil
	}
	w := p.OutputWriter()
	if w == nil {
		return rc, nil
	}
	return rc, wrapErr(sentinel, fn(w))
}

func (r *reporter) Env(key, value string) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Env")()

	e, rc, ok := routeTo[provider.EnvExporter](r, FeatureOutput, OutputEnabled, true, "env")
	if !ok {
		return rc, nil
	}
	return rc, wrapErr(errUtils.ErrCIEnvWriteFailed, e.WriteEnv(key, value))
}

func (r *reporter) Path(dir string) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Path")()

	e, rc, ok := routeTo[provider.EnvExporter](r, FeatureOutput, OutputEnabled, true, "path")
	if !ok {
		return rc, nil
	}
	return rc, wrapErr(errUtils.ErrCIEnvWriteFailed, e.AddPath(dir))
}

func (r *reporter) Mask(value string) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Mask")()

	rc := r.localReceipt(r.local(), "")
	if value == "" {
		return rc, nil
	}
	atmosio.RegisterSecret(value)
	if r.detected == nil || !Enabled(r.cfg) {
		return rc, nil
	}
	m, ok := r.detected.(provider.ValueMasker)
	if !ok {
		return rc, nil
	}
	rc = Receipt{Provider: r.detected.Name()}
	return rc, wrapErr(errUtils.ErrCIMaskFailed, m.MaskValue(value))
}

//nolint:gocritic // The Reporter interface takes Annotation by value to keep the call surface simple.
func (r *reporter) Annotate(annotation Annotation) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.Annotate")()

	a, rc, ok := routeTo[provider.Annotator](r, FeatureAnnotations, AnnotationsEnabled, false, "annotate")
	if !ok {
		return rc, nil
	}
	return rc, wrapErr(errUtils.ErrCIAnnotationFailed, a.Annotate([]Annotation{annotation}))
}

func (r *reporter) SARIF(ctx context.Context, report SARIFReport) (Receipt, error) {
	defer perf.Track(r.cfg, "ci.Reporter.SARIF")()

	s, rc, ok := routeTo[provider.SARIFReporter](r, FeatureResults, ResultsEnabled, true, "sarif")
	if !ok {
		return rc, nil
	}
	if rc.Local && report.SkipReason == "" {
		report.SkipReason = skipReason(rc)
	}
	return rc, wrapErr(errUtils.ErrCISARIFUploadFailed, s.ReportSARIF(ctx, report))
}

// skipReason words why a local rendering replaced a CI write: the switch that is off.
func skipReason(rc Receipt) string {
	switch rc.Gate {
	case "":
		return ""
	case FeatureForkGate:
		return "held for a fork pull request (set ci.allow_unsafe_fork_execution to release it)"
	default:
		return string(rc.Gate) + " is off"
	}
}

func (r *reporter) WithOutput(w io.Writer) Reporter {
	defer perf.Track(r.cfg, "ci.Reporter.WithOutput")()

	c := *r
	c.out = w
	return &c
}
