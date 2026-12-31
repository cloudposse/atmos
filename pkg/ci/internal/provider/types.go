// Package provider defines the CI/CD provider interface and related types.
package provider

import (
	"context"
	"io"

	"github.com/cloudposse/atmos/pkg/ci/cache"
)

//go:generate mockgen -typed -destination=../../mock_provider_test.go -package=ci github.com/cloudposse/atmos/pkg/ci/internal/provider Provider

// BaseResolution contains the resolved base commit for affected detection.
type BaseResolution struct {
	// Ref is a git reference (branch/tag). Mutually exclusive with SHA.
	Ref string

	// SHA is a git commit hash. Mutually exclusive with Ref.
	SHA string

	// HeadSHA is the PR head commit SHA for upload correlation with Atmos Pro.
	// Populated for pull_request events from event.pull_request.head.sha.
	// Empty for non-PR events (push, merge_group, etc.).
	HeadSHA string

	// TargetBranch is the PR target branch name (e.g., "main") when known.
	// Used by callers to recover from missing local refs by running a
	// targeted git fetch. Empty when the event has no notion of a target
	// branch (e.g., push events on the default branch).
	TargetBranch string

	// Source describes where the base was resolved from (for logging).
	Source string

	// EventType describes the CI event (e.g., "pull_request", "push").
	EventType string

	// Checkout classifies what commit the workflow actually checked out,
	// relative to the event payload (e.g., "head.sha", "merge-commit",
	// "synthetic-merge", "unknown"). Base-resolution strategies are only
	// correct for specific checkouts, so surfacing the classification in
	// logs makes wrong-base incidents diagnosable from a single line.
	// Empty for events where the distinction does not apply.
	Checkout string
}

// Provider represents a CI/CD provider (GitHub Actions, GitLab CI, etc.).
type Provider interface {
	// Name returns the provider name (e.g., "github-actions", "generic").
	Name() string

	// Detect returns true if this provider is active in the current environment.
	Detect() bool

	// Context returns CI metadata (run ID, PR info, etc.).
	Context() (*Context, error)

	// GetStatus returns PR/commit status for the current branch.
	GetStatus(ctx context.Context, opts StatusOptions) (*Status, error)

	// CreateCheckRun creates a new check run on a commit (like Atlantis status checks).
	CreateCheckRun(ctx context.Context, opts *CreateCheckRunOptions) (*CheckRun, error)

	// UpdateCheckRun updates an existing check run.
	UpdateCheckRun(ctx context.Context, opts *UpdateCheckRunOptions) (*CheckRun, error)

	// PostComment posts or upserts a PR/MR comment. Providers that do not
	// support comments should return errUtils.ErrCIOperationNotSupported.
	// Implementations use the marker string to find and update existing
	// comments on repeat runs (upsert); callers embed the marker in Body.
	PostComment(ctx context.Context, opts *PostCommentOptions) (*Comment, error)

	// OutputWriter returns a writer for CI outputs ($GITHUB_OUTPUT, etc.).
	OutputWriter() OutputWriter

	// ResolveBase returns the base commit for affected detection.
	// Returns nil if the provider cannot determine the base.
	ResolveBase() (*BaseResolution, error)
}

// EventMetadata is the read-only identity of the CI event that triggered the run.
type EventMetadata struct {
	// HeadSHA is the PR head (or merge-group head) commit SHA for upload correlation with Atmos Pro.
	// Empty when the event has none.
	HeadSHA string
}

// EventMetadataReader is an optional capability for reading event metadata straight from the CI
// event, without resolving a comparison base (no git operations, no fetches).
type EventMetadataReader interface {
	EventMetadata() (*EventMetadata, error)
}

// LabelReader is an optional capability for reading live labels on a CI review (PR/MR).
// Context identifies the review; implementations must not discover unrelated branch reviews.
type LabelReader interface {
	Labels(ctx context.Context, run *Context) ([]string, error)
}

// PullRequestRevision identifies the immutable PR head selected for plan verification.
type PullRequestRevision struct {
	// Number is the pull request number.
	Number int

	// HeadSHA is the pull request's head commit, where its plan ran before the merge.
	HeadSHA string
}

// MergedPullRequestResolver is an optional capability for mapping a commit on the base branch
// back to the pull request it came from. After a squash, merge, or rebase merge, the commit that
// lands on the base branch differs from the pull request's head commit. Workflows dispatched
// after the merge run on the landed commit, while the pull request's plan was stored under its
// head commit.
type MergedPullRequestResolver interface {
	// MergedPullRequest returns the merged pull request whose merge commit is sha. It returns
	// nil and no error when sha is not the merge commit of any merged pull request.
	MergedPullRequest(ctx context.Context, run *Context, sha string) (*PullRequestRevision, error)
}

// DebugModeDetector is an optional capability for providers that expose a
// "debug mode" signal set at the runner / step / job level (for example,
// GitHub Actions' ACTIONS_RUNNER_DEBUG and ACTIONS_STEP_DEBUG). Providers
// implement this when their platform has a documented way for users to opt
// into verbose diagnostic logging for a run.
type DebugModeDetector interface {
	// IsDebugMode reports whether the current run has debug logging enabled
	// at the CI provider level. Callers use this to auto-promote their own
	// log level.
	IsDebugMode() bool
}

// LogGrouper is an optional capability for providers that can group log output
// in the current run (for example, GitHub Actions' ::group:: workflow command).
type LogGrouper interface {
	// StartLogGroup opens a collapsible log group with the given title.
	StartLogGroup(title string) error

	// EndLogGroup closes the current log group.
	EndLogGroup() error
}

// LogGroupingSuppressor is an optional capability for providers that run in a
// context where log grouping must be disabled because stdout has to stay free
// of CI workflow-command metadata.
//
// A log group's `::group::`/`::endgroup::` markers have to bracket the stdout
// content they fold, and the CI runner does not guarantee ordering between
// stdout and stderr, so group markers cannot simply be moved to stderr the way
// standalone annotations can. The only safe option in such a context is to not
// emit them at all. The canonical case is a deprecated GitHub Action that
// captures the atmos process's stdout and parses it as JSON (e.g.
// cloudposse/github-action-atmos-get-settings): a `::group::` line on stdout
// would corrupt that JSON.
//
// When a detected provider reports true here, ci grouping is disabled for the
// whole run (every dimension and both grouping entry points). Annotations are
// unaffected — they remain on stderr regardless. See issue #3309.
type LogGroupingSuppressor interface {
	// SuppressLogGrouping reports whether log grouping must be disabled for the
	// current run to keep stdout free of CI workflow-command metadata.
	SuppressLogGrouping() bool
}

// CommitCommenter is an optional capability for providers that can comment on a commit,
// which is how a run with no pull request (a push) reports in the same place a pull request
// comment would. Providers without it make a commit-targeted comment fall back to local rendering.
type CommitCommenter interface {
	// PostCommitComment posts or upserts a comment on a commit, matching an existing comment
	// by the marker as PostComment does.
	PostCommitComment(ctx context.Context, opts *PostCommitCommentOptions) (*Comment, error)
}

// ConfigValidator is an optional capability for providers whose environment can be
// misconfigured in a way that must stop the run before any write is attempted, for
// example an unparsable API base URL that would otherwise send the token nowhere useful.
type ConfigValidator interface {
	// ValidateConfig returns an error when the provider's environment is unusable.
	ValidateConfig() error
}

// OutputBinder is implemented by providers that render locally and can be bound to a
// specific writer (for example a script step's stderr) instead of the global UI channel.
type OutputBinder interface {
	// BindOutput returns a provider that writes its local renderings to w.
	BindOutput(w io.Writer) Provider
}

// EnvExporter exports values to later steps of the same job (GitHub Actions:
// $GITHUB_ENV and $GITHUB_PATH).
type EnvExporter interface {
	// WriteEnv makes key=value visible to subsequent steps.
	WriteEnv(key, value string) error
	// AddPath prepends dir to PATH for subsequent steps.
	AddPath(dir string) error
}

// ValueMasker asks the provider to redact a value in its own log output
// (GitHub Actions: ::add-mask::).
type ValueMasker interface {
	// MaskValue registers value for redaction in the provider's logs.
	MaskValue(value string) error
}

// CacheProvider is an optional capability for CI providers that expose a remote
// build cache (for example, the GitHub Actions cache). Providers implement this
// when their platform offers a documented cache store reachable from within a
// run. Cache() returns errUtils.ErrCacheUnavailable when the provider is active
// but the cache cannot be reached in the current environment (e.g. the runtime
// cache token is absent).
type CacheProvider interface {
	// Cache returns the provider's cache backend.
	Cache() (cache.Backend, error)
}

// SBOMReport is a generated software bill of materials ready for publication.
// Content is already serialized in the declared format.
type SBOMReport struct {
	Filename string
	Format   string
	Content  []byte
}

// SBOMUpload identifies a provider-side publication of an SBOM.
type SBOMUpload struct {
	Provider string
	Location string
}

// SBOMUploader is an optional CI capability for publishing an SBOM generated
// by Atmos. Providers define the destination; callers must not assume that an
// SBOM publication imports dependencies into a provider's dependency graph.
type SBOMUploader interface {
	UploadSBOM(ctx context.Context, report SBOMReport) (*SBOMUpload, error)
}

// OutputWriter writes CI outputs (environment variables, job summaries, etc.).
type OutputWriter interface {
	// WriteOutput writes a key-value pair to CI outputs (e.g., $GITHUB_OUTPUT).
	WriteOutput(key, value string) error

	// WriteSummary writes content to the job summary (e.g., $GITHUB_STEP_SUMMARY).
	WriteSummary(content string) error
}

// Context contains CI run metadata.
type Context struct {
	// Provider is the name of the CI provider (e.g., "github-actions").
	Provider string

	// RunID is the unique identifier for this CI run.
	RunID string

	// RunNumber is the run number (increments per workflow).
	RunNumber int

	// RunURL links to this CI run's page (e.g. the GitHub Actions run URL). Empty when the provider cannot determine it.
	RunURL string

	// Workflow is the name of the workflow.
	Workflow string

	// Job is the name of the current job.
	Job string

	// Actor is the user or app that triggered the workflow.
	Actor string

	// EventName is the event that triggered the workflow (e.g., "push", "pull_request").
	EventName string

	// ElevatedEvent reports whether the triggering event runs with the base
	// repository's secrets while the workspace may contain untrusted fork
	// content (GitHub's pull_request_target and workflow_run). Providers set
	// this so the provider-agnostic fork-checkout safety gate can refuse to
	// clone fork content under these events without an explicit opt-in.
	// See docs/prd/native-ci/framework/fork-pr-trust-gate.md.
	ElevatedEvent bool

	// Ref is the git ref (e.g., "refs/heads/main").
	Ref string

	// Branch is the branch name (e.g., "main", "feature/foo").
	Branch string

	// SHA is the git commit SHA.
	SHA string

	// Repository is the full repository name (e.g., "owner/repo").
	Repository string

	// RepoOwner is the repository owner.
	RepoOwner string

	// RepoName is the repository name.
	RepoName string

	// ServerURL is the base URL of the SCM host running this CI
	// (e.g., "https://github.com" or a GitHub Enterprise URL).
	// Empty when the provider cannot determine it.
	ServerURL string

	// CloneURL is the URL to clone the current repository, used by
	// `atmos git clone` for CI checkout replacement. Each provider
	// constructs it from its own metadata; empty when the provider
	// cannot determine it.
	CloneURL string

	// PullRequest contains PR info if this is a pull request event.
	PullRequest *PRInfo

	// MergeQueue identifies the review associated with a merge-queue check run.
	// It is separate from PullRequest: the checkout and status target are still
	// the synthetic queue commit, not the pull request's head commit.
	MergeQueue *MergeQueueInfo
}

// MergeQueueInfo identifies the individual review whose queue checks are running.
// Earlier reviews may contribute code to the checkout, but do not supply its labels.
type MergeQueueInfo struct {
	PullRequestNumber int
	HeadRef           string
}

// PRInfo contains pull request metadata.
type PRInfo struct {
	// Number is the PR number.
	Number int

	// HeadRef is the source branch.
	HeadRef string

	// BaseRef is the target branch.
	BaseRef string

	// URL is the PR URL.
	URL string

	// Fork reports whether the pull request head lives in a fork of the base repository.
	Fork bool
}
