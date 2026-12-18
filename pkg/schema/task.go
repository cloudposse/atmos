package schema

import (
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/go-viper/mapstructure/v2"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/duration"
)

// Task type constants.
const (
	// TaskTypeShell is the default task type for shell commands.
	TaskTypeShell = "shell"
	// TaskTypeScript is the task type for inline scripts run by an explicit interpreter.
	TaskTypeScript = "script"
	// TaskTypeAtmos is the task type for atmos commands.
	TaskTypeAtmos = "atmos"
	// TaskTypeParallel is the task type for running nested steps concurrently.
	TaskTypeParallel = "parallel"
	// TaskTypeTest runs checks with a test report.
	TaskTypeTest = "test"
	// TaskTypeMatrix is the task type for expanding and running nested steps concurrently.
	TaskTypeMatrix = "matrix"
	// TaskTypeExec is the task type for commands that replace the Atmos
	// process entirely (shell exec semantics). Must be the final step.
	TaskTypeExec = "exec"
	// TaskTypeCast records nested steps or a scripted shell session as an asciicast.
	TaskTypeCast = "cast"
	// TaskTypeSimulate records simulated terminal activity inside a cast step.
	TaskTypeSimulate = "simulate"
	// TaskTypeScreenshot captures a mid-recording still-image marker inside a cast step.
	TaskTypeScreenshot = "screenshot"
	// TaskTypeWorkdir provisions a mutable working directory from a source.
	TaskTypeWorkdir = "workdir"
	// TaskTypeWait is the action step that blocks until the background step(s)
	// named in `for:` are ready (a service's health check) or complete.
	TaskTypeWait = "wait"
	// TaskTypeWaitAll is the action step that blocks until all background steps
	// in scope are ready/complete.
	TaskTypeWaitAll = "wait-all"
	// TaskTypeCancel is the action step that gracefully tears down the background
	// step(s) named in `for:`.
	TaskTypeCancel = "cancel"
)

const (
	taskMapKeyPrompt = "prompt"
	taskMapKeySteps  = "steps"
)

// Sentinel errors for task validation.
var (
	// ErrTaskInvalidFormat is returned when a task has an invalid format.
	ErrTaskInvalidFormat = errors.New("invalid task format")
	// ErrTaskUnexpectedNodeKind is returned when a task node has an unexpected kind.
	ErrTaskUnexpectedNodeKind = errors.New("unexpected task node kind")
	// ErrTaskUnknownField is recorded on a step that sets a field no step has, so a misspelling is
	// reported instead of silently dropped.
	ErrTaskUnknownField = errors.New("unknown field")
)

// Inputs declares a step's freshness inputs, replacing go-task's sources:/generates:/status:
// with fields that feed CEL facts consumed via the existing `when:` condition engine rather
// than a second, bespoke skip mechanism. See pkg/runner/freshness for the checker that computes
// these facts, and pkg/condition for how they're exposed to `when:`. Inputs stays a general
// container (not narrowed to just file globs) since sources are one kind of input among others
// that may be added later.
type Inputs struct {
	// Sources lists glob patterns for files whose content determines checksum.changed /
	// contributes to timestamp.changed. Exposed to `when:` as the resolved match list (`sources`).
	Sources []string `yaml:"sources,omitempty" json:"sources,omitempty" mapstructure:"sources"`
}

// Artifacts declares a step's expected output files -- a sibling of Inputs, not nested inside
// it (sources are inputs; artifacts are outputs, and the two must not be conflated under one
// container). A missing Artifacts path always forces checksum.changed/timestamp.changed to true,
// regardless of Inputs.Sources. Exposed to `when:` as the resolved match list (`artifacts`).
type Artifacts struct {
	// Paths lists glob patterns for this step's expected output files. Named Paths, not Files,
	// since artifacts aren't always known file-by-file (e.g. a directory glob).
	Paths []string `yaml:"paths,omitempty" json:"paths,omitempty" mapstructure:"paths"`
	// Images lists container image references (`registry/repository:tag`) this step is expected
	// to publish. An image that does not resolve in its registry is a missing artifact, exactly
	// like a Paths pattern that matches nothing. Unlike Paths, an image is remote state: with no
	// Inputs declared, existence alone decides freshness and no local checksum record is needed,
	// so a fresh CI runner skips the step when another run already published the image.
	Images []string `yaml:"images,omitempty" json:"images,omitempty" mapstructure:"images"`
}

// Preconditions declares tools that must already be on PATH for this step's work to be considered
// already satisfied -- a lighter, inline, single-step-skip variant of the type: require/assert
// step's hard preconditions gate (see pkg/runner/step/require.go), not a new concept. Deliberately
// not named Expect: Task/WorkflowStep already has an unrelated Expect *Expect field (the
// post-hoc success criteria of http and shell steps), and even without that collision, expect: is
// established elsewhere (HTTP step, CLI test-runner) as a post-hoc outcome assertion, whereas
// this is a pre-hoc gate checked before the step runs. Plural, matching Inputs/Artifacts/
// Dependencies: the block can hold multiple check kinds (currently Tools; more may follow).
type Preconditions struct {
	// Tools lists executable names resolved via exec.LookPath (no shell, so no
	// which-vs-where cross-platform mismatch). preconditions.success is true iff every entry
	// resolves without error.
	Tools []string `yaml:"tools,omitempty" json:"tools,omitempty" mapstructure:"tools"`
}

// Task represents a unit of work that can be executed.
// This type unifies workflow steps and custom command steps,
// supporting both simple string syntax and structured syntax.
type Task struct {
	// Core fields.
	Name string `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	// Command is the command to execute.
	Command string `yaml:"command,omitempty" json:"command,omitempty" mapstructure:"command"`
	// Script is the inline script body for TaskTypeScript. Mutually exclusive with Source.
	Script string `yaml:"script,omitempty" json:"script,omitempty" mapstructure:"script"`
	// Interpreter is the executable used to run Script for TaskTypeScript. It is inferred from the extension of Source when omitted.
	Interpreter string `yaml:"interpreter,omitempty" json:"interpreter,omitempty" mapstructure:"interpreter"`
	// ScriptSource is the absolute path of the file Script was read from (a local !include or
	// !include.raw in a custom command). Loaders set it; it has no YAML or JSON key.
	ScriptSource string `yaml:"-" json:"-" mapstructure:"script_source"`
	// LiteralFields lists the fields of this step that were written with the !literal tag, so the
	// runner uses them exactly as written instead of rendering them as templates. Loaders set it;
	// it has no YAML or JSON key. See WorkflowStep.LiteralFields.
	LiteralFields []string `yaml:"-" json:"-" mapstructure:"literal_fields"`
	// Type specifies the step type: shell, script, atmos, exec, cast, simulate, workdir, or another registered step kind. Defaults to shell.
	Type string `yaml:"type,omitempty" json:"type,omitempty" mapstructure:"type"`
	// Timeout specifies the maximum duration for the task as a Go duration string (for example
	// "30s"). It may be a template; the step runner renders and parses it when the step starts, so
	// a templated value does not fail config loading. Empty means no timeout.
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty" mapstructure:"timeout"`
	// Stack specifies the stack to use for atmos commands.
	Stack string `yaml:"stack,omitempty" json:"stack,omitempty" mapstructure:"stack"`
	// WorkingDirectory specifies the working directory for the command.
	WorkingDirectory string `yaml:"working_directory,omitempty" json:"working_directory,omitempty" mapstructure:"working_directory"`
	// Retry specifies retry configuration for failed tasks.
	Retry *RetryConfig `yaml:"retry,omitempty" json:"retry,omitempty" mapstructure:"retry"`
	// Identity specifies the authentication identity to use.
	Identity string `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
	// Needs lists sibling task names that must complete before this task can run.
	Needs []string `yaml:"needs,omitempty" json:"needs,omitempty" mapstructure:"needs"`
	// When controls whether the task runs.
	When Condition `yaml:"when,omitempty" json:"when,omitempty" mapstructure:"when"`
	// Continue controls whether a failure of this task is forgiven: subsequent tasks still run
	// and the overall command/workflow exit status is unaffected (like GitHub Actions'
	// continue-on-error). Evaluated against this task's own outcome after it runs, unlike When
	// (evaluated before, against the running status). Unset means no forgiveness (today's
	// fail-stop behavior, unchanged).
	Continue Condition `yaml:"continue,omitempty" json:"continue,omitempty" mapstructure:"continue"`
	// LoadError records a problem found while decoding this step from the merged configuration that
	// must not fail the whole config load (for example an unknown `retry:` key). The registrar of the
	// command and the step executor report it. It has no YAML, JSON, or mapstructure key.
	LoadError error `yaml:"-" json:"-" mapstructure:"-"`
	// Interactive attaches host stdin to the step and lets the step handle Ctrl-C (like docker -i).
	Interactive bool `yaml:"interactive,omitempty" json:"interactive,omitempty" mapstructure:"interactive"`
	// Tty allocates a pseudo-terminal for the step (like docker -t). Combine with interactive for full terminal sessions.
	Tty bool `yaml:"tty,omitempty" json:"tty,omitempty" mapstructure:"tty"`

	// Interactive step fields.
	Prompt         string          `yaml:"prompt,omitempty" json:"prompt,omitempty" mapstructure:"prompt"`                // Prompt text for interactive types.
	SimulatePrompt *SimulatePrompt `yaml:"-" json:"simulate_prompt,omitempty" mapstructure:"simulate_prompt"`             // Structured prompt for cast simulation steps.
	Options        []string        `yaml:"options,omitempty" json:"options,omitempty" mapstructure:"options"`             // Options for choose/filter.
	Default        string          `yaml:"default,omitempty" json:"default,omitempty" mapstructure:"default"`             // Default value.
	Placeholder    string          `yaml:"placeholder,omitempty" json:"placeholder,omitempty" mapstructure:"placeholder"` // Input placeholder.
	Password       bool            `yaml:"password,omitempty" json:"password,omitempty" mapstructure:"password"`          // Mask input.
	Multiple       bool            `yaml:"multiple,omitempty" json:"multiple,omitempty" mapstructure:"multiple"`          // Allow multiple selection.
	Limit          int             `yaml:"limit,omitempty" json:"limit,omitempty" mapstructure:"limit"`                   // Selection limit.

	// Output/UI step fields.
	Content   string           `yaml:"content,omitempty" json:"content,omitempty" mapstructure:"content"`       // Content for output types (supports templates).
	Title     string           `yaml:"title,omitempty" json:"title,omitempty" mapstructure:"title"`             // Title for spin/pager.
	Data      []map[string]any `yaml:"data,omitempty" json:"data,omitempty" mapstructure:"data"`                // Data for table type.
	Columns   []string         `yaml:"columns,omitempty" json:"columns,omitempty" mapstructure:"columns"`       // Columns for table.
	Separator string           `yaml:"separator,omitempty" json:"separator,omitempty" mapstructure:"separator"` // Separator for join type (default: newline).

	// File picker fields.
	Path       string   `yaml:"path,omitempty" json:"path,omitempty" mapstructure:"path"`                   // Starting path for file picker, or target path for workdir.
	Source     any      `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`             // Source: workdir provisioning (string or source map), or a local path (string only): a directory/file for archive and publish steps, a script file for script steps, or a VHS tape file for cast steps.
	Reset      bool     `yaml:"reset,omitempty" json:"reset,omitempty" mapstructure:"reset"`                // Reset the target path before provisioning.
	Extensions []string `yaml:"extensions,omitempty" json:"extensions,omitempty" mapstructure:"extensions"` // File extensions filter.

	// Display configuration.
	Output         string                `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`       // Output mode: viewport, raw, log, none.
	CastOutput     *CastOutput           `yaml:"-" json:"cast_output,omitempty" mapstructure:"cast_output"`            // Structured output for cast artifacts.
	ParallelOutput *ParallelOutputConfig `yaml:"-" json:"parallel_output,omitempty" mapstructure:"parallel_output"`    // Structured output for parallel/matrix.
	Height         int                   `yaml:"height,omitempty" json:"height,omitempty" mapstructure:"height"`       // Height for write type (editor lines).
	Viewport       *ViewportConfig       `yaml:"viewport,omitempty" json:"viewport,omitempty" mapstructure:"viewport"` // Viewport settings for output mode.
	Count          int                   `yaml:"count,omitempty" json:"count,omitempty" mapstructure:"count"`          // Count for linebreak type.

	// Style step fields (like gum style).
	Foreground string `yaml:"foreground,omitempty" json:"foreground,omitempty" mapstructure:"foreground"` // Foreground color.
	// Background is the style background color. The YAML key `background:` is polymorphic
	// (see UnmarshalYAML): a string value sets this color; a boolean value sets BackgroundAsync.
	Background       string `yaml:"-" json:"background,omitempty" mapstructure:"background"`                                         // Background color (string-valued `background:`).
	Border           string `yaml:"border,omitempty" json:"border,omitempty" mapstructure:"border"`                                  // Border style: none, hidden, normal, rounded, thick, double.
	BorderForeground string `yaml:"border_foreground,omitempty" json:"border_foreground,omitempty" mapstructure:"border_foreground"` // Border foreground color.
	BorderBackground string `yaml:"border_background,omitempty" json:"border_background,omitempty" mapstructure:"border_background"` // Border background color.
	Padding          string `yaml:"padding,omitempty" json:"padding,omitempty" mapstructure:"padding"`                               // Padding: "1" or "1 2" or "1 2 1 2" (top, right, bottom, left).
	Margin           string `yaml:"margin,omitempty" json:"margin,omitempty" mapstructure:"margin"`                                  // Margin: "1" or "1 2" or "1 2 1 2" (top, right, bottom, left).
	Width            int    `yaml:"width,omitempty" json:"width,omitempty" mapstructure:"width"`                                     // Fixed width.
	Align            string `yaml:"align,omitempty" json:"align,omitempty" mapstructure:"align"`                                     // Text alignment: left, center, right.
	Bold             bool   `yaml:"bold,omitempty" json:"bold,omitempty" mapstructure:"bold"`                                        // Bold text.
	Italic           bool   `yaml:"italic,omitempty" json:"italic,omitempty" mapstructure:"italic"`                                  // Italic text.
	Underline        bool   `yaml:"underline,omitempty" json:"underline,omitempty" mapstructure:"underline"`                         // Underline text.
	Strikethrough    bool   `yaml:"strikethrough,omitempty" json:"strikethrough,omitempty" mapstructure:"strikethrough"`             // Strikethrough text.
	Faint            bool   `yaml:"faint,omitempty" json:"faint,omitempty" mapstructure:"faint"`                                     // Faint/dim text.
	Markdown         bool   `yaml:"markdown,omitempty" json:"markdown,omitempty" mapstructure:"markdown"`                            // Render content as markdown.

	// Log step fields.
	Level  string            `yaml:"level,omitempty" json:"level,omitempty" mapstructure:"level"`    // Log level: trace, debug, info, warn, error.
	Fields map[string]string `yaml:"fields,omitempty" json:"fields,omitempty" mapstructure:"fields"` // Structured log fields (key-value pairs).

	// Say step fields.
	Voice []string `yaml:"voice,omitempty" json:"voice,omitempty" mapstructure:"voice"` // Ordered voice candidates; first one installed on the host wins.
	Rate  string   `yaml:"rate,omitempty" json:"rate,omitempty" mapstructure:"rate"`    // Speech rate: slow, normal, fast.
	Print string   `yaml:"print,omitempty" json:"print,omitempty" mapstructure:"print"` // Print policy: fallback, always, never.

	// Environment variables (supports templates).
	Env map[string]string `yaml:"env,omitempty" json:"env,omitempty" mapstructure:"env"`

	// Command/scanner step arguments (supports templates).
	Args []string `yaml:"args,omitempty" json:"args,omitempty" mapstructure:"args"`

	// With holds type-specific step parameters for non-container step types.
	With map[string]any `yaml:"-" json:"with,omitempty" mapstructure:"with"`

	// Env step type fields.
	Vars   map[string]string `yaml:"vars,omitempty" json:"vars,omitempty" mapstructure:"vars"`       // Variables to set for env step type.
	Export *bool             `yaml:"export,omitempty" json:"export,omitempty" mapstructure:"export"` // Whether env-step values reach later child processes (default true).

	// Exit step type fields.
	Code int `yaml:"code,omitempty" json:"code,omitempty" mapstructure:"code"` // Exit code for exit step type.

	// HTTP step type fields (type: http; also accepts the alias type: webhook).
	URL             string            `yaml:"url,omitempty" json:"url,omitempty" mapstructure:"url"`                                        // Request URL (required, supports templates).
	Method          string            `yaml:"method,omitempty" json:"method,omitempty" mapstructure:"method"`                               // HTTP method/verb: GET (default), POST, PUT, PATCH, DELETE, HEAD, OPTIONS.
	Headers         map[string]string `yaml:"headers,omitempty" json:"headers,omitempty" mapstructure:"headers"`                            // Request headers (supports templates).
	Query           map[string]string `yaml:"query,omitempty" json:"query,omitempty" mapstructure:"query"`                                  // Query-string parameters (supports templates).
	Body            string            `yaml:"body,omitempty" json:"body,omitempty" mapstructure:"body"`                                     // Raw request body (supports templates); mutually exclusive with form.
	Form            map[string]string `yaml:"form,omitempty" json:"form,omitempty" mapstructure:"form"`                                     // Form/JSON body params; mutually exclusive with body.
	Expect          *Expect           `yaml:"expect,omitempty" json:"expect,omitempty" mapstructure:"expect"`                               // Success criteria: HTTP status/response, or command stdout/stderr/output.
	ResponseFile    string            `yaml:"response_file,omitempty" json:"response_file,omitempty" mapstructure:"response_file"`          // Path that receives the streamed response body (relative to the working directory); replaced only when the request succeeds.
	Checksum        string            `yaml:"checksum,omitempty" json:"checksum,omitempty" mapstructure:"checksum"`                         // Expected digest of the response_file body as <algorithm>:<hex> (md5, sha1, sha256, or sha512).
	S3Read          string            `yaml:"s3_read,omitempty" json:"s3_read,omitempty" mapstructure:"s3_read"`                            // Dedicated environment prefix for signed S3 GET and HEAD requests.
	FollowRedirects *bool             `yaml:"follow_redirects,omitempty" json:"follow_redirects,omitempty" mapstructure:"follow_redirects"` // Follow HTTP redirects by default. Set false to check the first response.
	Check           *bool             `yaml:"check,omitempty" json:"check,omitempty" mapstructure:"check"`                                  // Whether an unexpected status or transport error fails the step (default true); false returns it as the result.

	// Cast step and session action fields.
	Mode        string        `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`                         // Cast mode: steps or session.
	Shell       string        `yaml:"shell,omitempty" json:"shell,omitempty" mapstructure:"shell"`                      // Shell for session mode.
	ShellInit   string        `yaml:"shell_init,omitempty" json:"shell_init,omitempty" mapstructure:"shell_init"`       // Session shell initialization: clean (default), user, or an rc file path.
	WriteRate   string        `yaml:"write_rate,omitempty" json:"write_rate,omitempty" mapstructure:"write_rate"`       // Default delay between written bytes.
	KeyInterval string        `yaml:"key_interval,omitempty" json:"key_interval,omitempty" mapstructure:"key_interval"` // Default delay between repeated keys.
	Jitter      float64       `yaml:"jitter,omitempty" json:"jitter,omitempty" mapstructure:"jitter"`                   // Deterministic typing delay variance for simulated typed cast steps.
	Cursor      bool          `yaml:"cursor,omitempty" json:"cursor,omitempty" mapstructure:"cursor"`                   // Show a simulated cursor for cast simulate steps.
	CursorSet   bool          `yaml:"-" json:"-" mapstructure:"cursor_set"`                                             // Internal marker for explicit cursor values.
	Text        string        `yaml:"text,omitempty" json:"text,omitempty" mapstructure:"text"`                         // Text for write/wait actions.
	Regex       string        `yaml:"regex,omitempty" json:"regex,omitempty" mapstructure:"regex"`                      // Regex for wait actions.
	Key         string        `yaml:"key,omitempty" json:"key,omitempty" mapstructure:"key"`                            // Key name for key actions.
	Duration    string        `yaml:"duration,omitempty" json:"duration,omitempty" mapstructure:"duration"`             // Duration for pause actions and cast playback groups.
	Interval    string        `yaml:"interval,omitempty" json:"interval,omitempty" mapstructure:"interval"`             // Per-key repeat delay override.
	Repeat      int           `yaml:"repeat,omitempty" json:"repeat,omitempty" mapstructure:"repeat"`                   // Key repeat count.
	Defaults    *CastDefaults `yaml:"defaults,omitempty" json:"defaults,omitempty" mapstructure:"defaults"`             // Cast child defaults.

	// Container step fields.
	//
	// Action selects the container verb; its parameters are supplied under the single
	// `with:` key. Build/Push/Run/Inspect are populated from `with:` by UnmarshalYAML
	// based on Action, so they carry no YAML key (see decodeContainerWith).
	//
	// Only cross-cutting execution modifiers stay top-level (provider, runtime_auto_start,
	// container). All action parameters — image, command, ports, mounts, healthcheck, etc. —
	// live under `with:` (decoded into Build/Run/Push/Inspect).
	Action           string                `yaml:"action,omitempty" json:"action,omitempty" mapstructure:"action"` // build, push, run, inspect.
	Build            *ContainerBuildStep   `yaml:"-" json:"build,omitempty" mapstructure:"build"`
	Push             *ContainerPushStep    `yaml:"-" json:"push,omitempty" mapstructure:"push"`
	Run              *ContainerRunStep     `yaml:"-" json:"run,omitempty" mapstructure:"run"`
	Inspect          *ContainerInspectStep `yaml:"-" json:"inspect,omitempty" mapstructure:"inspect"`
	RuntimeAutoStart bool                  `yaml:"runtime_auto_start,omitempty" json:"runtime_auto_start,omitempty" mapstructure:"runtime_auto_start"`
	Provider         string                `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"`    // auto, docker, podman, or empty for auto-detect.
	Container        *WorkflowContainer    `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"` // Workflow container override or false to run on host.

	// Target selects a named component target or an inline publishing target.
	Target any `yaml:"target,omitempty" json:"target,omitempty" mapstructure:"target" jsonschema:"oneof_type=string;object"`

	// Archive step fields (type: archive). Action reuses the container step's
	// Action field (create | extract | update | replace); Source reuses the
	// workdir step's Source field (archive requires it to be a string path).
	Format      string   `yaml:"format,omitempty" json:"format,omitempty" mapstructure:"format"`                // zip | tar | tgz | tar.bz2 | tar.xz; inferred from destination/source extension when omitted.
	Destination string   `yaml:"destination,omitempty" json:"destination,omitempty" mapstructure:"destination"` // Archive output/extraction path, or publish path relative to its target.
	Subpath     string   `yaml:"subpath,omitempty" json:"subpath,omitempty" mapstructure:"subpath"`             // Pack: nest source content under this path inside the archive. Extract: only extract this path, prefix stripped.
	Include     []string `yaml:"include,omitempty" json:"include,omitempty" mapstructure:"include"`             // Glob(s); keep only matching files.
	Exclude     []string `yaml:"exclude,omitempty" json:"exclude,omitempty" mapstructure:"exclude"`             // Glob(s); drop matching files, evaluated before include.
	// Mtime controls the modification-time metadata stamped into each archive entry
	// (not the source files on disk, not the archive file's own OS-level mtime):
	// filesystem (default, same as omitting the field) | epoch (one shared timestamp
	// for the whole archive) | git (per-entry timestamps). epoch/git also normalize
	// permission bits. See docs/prd/archive-step.md.
	Mtime string `yaml:"mtime,omitempty" json:"mtime,omitempty" mapstructure:"mtime"`

	// Artifact step fields (type: artifact). Action, Source, and Destination reuse the container,
	// workdir/archive, and archive fields; Source must be a plain string path for this step. The
	// step's own Name, Output, and Artifacts keep their runner meaning: the artifact's name is
	// ArtifactName, its kind ArtifactKind. A list or search step's scalar `query:` is SearchQuery.

	Repository     string                `yaml:"repository,omitempty" json:"repository,omitempty" mapstructure:"repository"`                                 // Configured artifact repository alias.
	ArtifactName   string                `yaml:"artifact_name,omitempty" json:"artifact_name,omitempty" mapstructure:"artifact_name"`                        // Artifact name (publish; list restricts to one name).
	Version        string                `yaml:"version,omitempty" json:"version,omitempty" mapstructure:"version"`                                          // Artifact version (publish).
	ArtifactKind   string                `yaml:"artifact_kind,omitempty" json:"artifact_kind,omitempty" mapstructure:"artifact_kind"`                        // Artifact kind (publish); defaults to files.
	Force          bool                  `yaml:"force,omitempty" json:"force,omitempty" mapstructure:"force"`                                                // Replace conflicting state (publish, pull, copy).
	ArtifactDryRun bool                  `yaml:"dry_run,omitempty" json:"dry_run,omitempty" mapstructure:"dry_run"`                                          // Validate and plan a publication without writing. Distinct from DryRun, which executors set.
	Metadata       *ArtifactStepMetadata `yaml:"metadata,omitempty" json:"metadata,omitempty" mapstructure:"metadata"`                                       // Publish metadata (labels).
	Labels         any                   `yaml:"labels,omitempty" json:"labels,omitempty" mapstructure:"labels" jsonschema:"oneof_type=string;array;object"` // List and search label selectors: a key=value string, a list of them, or a mapping.
	Readme         string                `yaml:"readme,omitempty" json:"readme,omitempty" mapstructure:"readme"`                                             // README path, relative to the publish source directory.
	Changelog      string                `yaml:"changelog,omitempty" json:"changelog,omitempty" mapstructure:"changelog"`                                    // CHANGELOG path, relative to the publish source directory.
	Ref            string                `yaml:"ref,omitempty" json:"ref,omitempty" mapstructure:"ref"`                                                      // Artifact reference: name:version or name@sha256:<digest>.
	From           string                `yaml:"from,omitempty" json:"from,omitempty" mapstructure:"from"`                                                   // Copy source repository alias.
	To             string                `yaml:"to,omitempty" json:"to,omitempty" mapstructure:"to"`                                                         // Copy destination repository alias.
	Document       string                `yaml:"document,omitempty" json:"document,omitempty" mapstructure:"document"`                                       // Document to show: readme or changelog.
	SearchQuery    string                `yaml:"-" json:"search_query,omitempty" mapstructure:"search_query"`                                                // Search text, decoded from a scalar `query:`.
	Refresh        bool                  `yaml:"refresh,omitempty" json:"refresh,omitempty" mapstructure:"refresh"`                                          // Bypass cached discovery snapshots (list, search).

	// Require step type fields (type: require; also accepts the alias type: assert).
	// The step is a read-only preconditions gate: it never mutates PATH or the environment.
	Tools []string `yaml:"tools,omitempty" json:"tools,omitempty" mapstructure:"tools"` // Executables that must be found on PATH (supports templates).
	Files []string `yaml:"files,omitempty" json:"files,omitempty" mapstructure:"files"` // Paths that must exist (supports templates).
	Dirs  []string `yaml:"dirs,omitempty" json:"dirs,omitempty" mapstructure:"dirs"`    // Directories that must exist (supports templates).
	Hint  string   `yaml:"hint,omitempty" json:"hint,omitempty" mapstructure:"hint"`    // Extra remediation note appended to the failure error (supports templates).

	// Inputs declares this step's freshness sources, exposing checksum.changed/timestamp.changed/
	// sources as `when:` CEL facts. See pkg/runner/freshness. An unset `when:` alongside a non-nil
	// Inputs or Artifacts implicitly means `when: checksum.changed`, mirroring the existing
	// implicit-success default for `when:`.
	Inputs *Inputs `yaml:"inputs,omitempty" json:"inputs,omitempty" mapstructure:"inputs"`

	// Artifacts declares this step's expected output files -- a sibling of Inputs, not nested
	// inside it. See the Artifacts type doc for why.
	Artifacts *Artifacts `yaml:"artifacts,omitempty" json:"artifacts,omitempty" mapstructure:"artifacts"`

	// Preconditions declares tools that must already be on PATH for this step to be considered
	// already satisfied, exposing preconditions.success as a `when:` CEL fact. An unset `when:`
	// alongside a non-nil Preconditions (and no Inputs/Artifacts) implicitly means
	// `when: "!preconditions.success"` -- note the negation: success means already-satisfied,
	// i.e. skip, the opposite polarity from checksum.changed. See the Preconditions type doc.
	Preconditions *Preconditions `yaml:"preconditions,omitempty" json:"preconditions,omitempty" mapstructure:"preconditions"`

	// Outputs declares named outputs derived from the step result.
	Outputs map[string]string `yaml:"outputs,omitempty" json:"outputs,omitempty" mapstructure:"outputs"`

	// Show configuration for this step (overrides workflow-level show settings).
	Show *ShowConfig `yaml:"show,omitempty" json:"show,omitempty" mapstructure:"show"`

	// Control step fields for parallel, matrix, and test groups.
	Steps          []WorkflowStep      `yaml:"steps,omitempty" json:"steps,omitempty" mapstructure:"steps"`
	MaxConcurrency int                 `yaml:"max_concurrency,omitempty" json:"max_concurrency,omitempty" mapstructure:"max_concurrency"`
	Matrix         map[string][]string `yaml:"matrix,omitempty" json:"matrix,omitempty" mapstructure:"matrix"`
	Fail           *ParallelFailConfig `yaml:"fail,omitempty" json:"fail,omitempty" mapstructure:"fail"`

	// BackgroundAsync marks a container step to run asynchronously (decoded from a
	// boolean-valued `background:` key); a string-valued `background:` sets the style color.
	// In v1 the validator accepts `background: true` only on `type: container` steps.
	BackgroundAsync bool `yaml:"-" json:"background_async,omitempty" mapstructure:"background_async"`
	// Ready is the readiness check of a `background: true` shell step: a pattern matched against
	// the combined output, or a mapping of stdout/stderr/output to patterns. The step is ready the
	// first time its output matches; `wait`, `wait-all`, and the implicit gate before the next
	// foreground step block until then. Without it, a background step is ready once started.
	Ready *StepReady `yaml:"ready,omitempty" json:"ready,omitempty" mapstructure:"ready"`
	// For lists the background step name(s) a `wait`/`cancel` action step targets.
	For []string `yaml:"-" json:"for,omitempty" mapstructure:"for"`

	// DryRun is set by executors and is not read from user configuration.
	DryRun bool `yaml:"-" json:"-" mapstructure:"-"`
}

// UnmarshalYAML handles keys whose meaning depends on shape or a sibling field:
//   - `output`     : scalar mode string or a structured ParallelOutputConfig.
//   - `with`       : the container action's parameters, decoded into Build/Run/Push/Inspect by `action`.
//   - `background` : boolean async marker, or a string style color.
//   - `for`        : scalar or sequence of target step names (wait/cancel).
//
//nolint:dupl // Task and WorkflowStep need distinct receivers while decoding the same YAML shape.
func (task *Task) UnmarshalYAML(value *yaml.Node) error {
	type plain Task
	// Decode into a zero-value temp first so a reused receiver does not retain
	// fields omitted from this YAML node (Decode merges into the destination).
	var fresh plain
	if err := ValidateRetryNode(value); err != nil {
		return err
	}
	nodes, sanitized := splitStepPolymorphicNodes(value)
	if err := sanitized.Decode(&fresh); err != nil {
		return err
	}
	*task = Task(fresh)
	task.CursorSet = mappingHasField(value, "cursor")
	return applyStepPolymorphicNodes(nodes, task.Type, task.Action, &stepPolyTargets{
		output:    &task.Output,
		prompt:    &task.Prompt,
		simPrompt: &task.SimulatePrompt,
		cast:      &task.CastOutput,
		parallel:  &task.ParallelOutput,
		async:     &task.BackgroundAsync,
		color:     &task.Background,
		forList:   &task.For,
		steps:     &task.Steps,
		query:     &task.Query,
		search:    &task.SearchQuery,
		generic:   &task.With,
		container: containerActionTargets{Build: &task.Build, Run: &task.Run, Push: &task.Push, Inspect: &task.Inspect},
	})
}

// Tasks is a slice of Task that supports flexible YAML unmarshaling.
// It can parse both simple string syntax and structured syntax:
//
// Simple syntax:
//
//	steps:
//	  - "echo hello"
//	  - "echo world"
//
// Structured syntax:
//
//	steps:
//	  - name: greet
//	    command: echo hello
//	    timeout: 30s
//
// Mixed syntax:
//
//	steps:
//	  - "echo simple"
//	  - name: complex
//	    command: echo structured
//	    timeout: 5m
type Tasks []Task

// UnmarshalYAML implements custom YAML unmarshaling for Tasks.
// It handles both string elements (simple syntax) and mapping elements (structured syntax).
func (t *Tasks) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.SequenceNode {
		return fmt.Errorf("%w: expected sequence, got %v", ErrTaskInvalidFormat, value.Kind)
	}

	tasks := make([]Task, 0, len(value.Content))
	for i, node := range value.Content {
		var task Task
		switch node.Kind {
		case yaml.ScalarNode:
			// Simple string syntax: "echo hello" -> shell command.
			task.Command = node.Value
			task.Type = TaskTypeShell
		case yaml.MappingNode:
			// Structured syntax: {command: "echo hello", timeout: "30s"}.
			if err := node.Decode(&task); err != nil {
				return fmt.Errorf("failed to decode task at index %d: %w", i, err)
			}
			// Default type to TaskTypeShell if not specified.
			if task.Type == "" {
				task.Type = TaskTypeShell
			}
		default:
			return fmt.Errorf("%w at index %d: got %v (expected string or mapping)", ErrTaskUnexpectedNodeKind, i, node.Kind)
		}
		tasks = append(tasks, task)
	}
	*t = tasks
	return nil
}

// ToWorkflowStep converts a Task to a WorkflowStep for backward compatibility.
//
//nolint:funlen,revive // Compatibility conversion must remain an explicit field-by-field mapping.
func (task *Task) ToWorkflowStep() WorkflowStep {
	return WorkflowStep{
		// Core fields.
		Name:             task.Name,
		Command:          task.Command,
		Script:           task.Script,
		Interpreter:      task.Interpreter,
		ScriptSource:     task.ScriptSource,
		LiteralFields:    task.LiteralFields,
		Type:             task.Type,
		Stack:            task.Stack,
		WorkingDirectory: task.WorkingDirectory,
		Retry:            task.Retry,
		Identity:         task.Identity,
		Needs:            task.Needs,
		When:             task.When,
		Continue:         task.Continue,
		Interactive:      task.Interactive,
		Tty:              task.Tty,
		LoadError:        task.LoadError,

		// Interactive step fields.
		Prompt:         task.Prompt,
		SimulatePrompt: task.SimulatePrompt,
		Options:        task.Options,
		Default:        task.Default,
		Placeholder:    task.Placeholder,
		Password:       task.Password,
		Multiple:       task.Multiple,
		Limit:          task.Limit,

		// Output/UI step fields.
		Content:   task.Content,
		Title:     task.Title,
		Data:      task.Data,
		Columns:   task.Columns,
		Separator: task.Separator,

		// File picker fields.
		Path:       task.Path,
		Source:     task.Source,
		Reset:      task.Reset,
		Extensions: task.Extensions,

		// Display configuration.
		Output:         task.Output,
		CastOutput:     task.CastOutput,
		ParallelOutput: task.ParallelOutput,
		Height:         task.Height,
		Viewport:       task.Viewport,
		Timeout:        task.Timeout,
		Count:          task.Count,

		// Style step fields.
		Foreground:       task.Foreground,
		Background:       task.Background,
		Border:           task.Border,
		BorderForeground: task.BorderForeground,
		BorderBackground: task.BorderBackground,
		Padding:          task.Padding,
		Margin:           task.Margin,
		Width:            task.Width,
		Align:            task.Align,
		Bold:             task.Bold,
		Italic:           task.Italic,
		Underline:        task.Underline,
		Strikethrough:    task.Strikethrough,
		Faint:            task.Faint,
		Markdown:         task.Markdown,

		// Log step fields.
		Level:  task.Level,
		Fields: task.Fields,

		// Say step fields.
		Voice: task.Voice,
		Rate:  task.Rate,
		Print: task.Print,

		// Environment variables.
		Env: task.Env,

		// Command/scanner step arguments.
		Args: task.Args,

		// Type-specific step parameters.
		With: task.With,

		// Env step type fields.
		Vars:   task.Vars,
		Export: task.Export,

		// Exit step type fields.
		Code: task.Code,

		// HTTP step type fields.
		URL:             task.URL,
		Method:          task.Method,
		Headers:         task.Headers,
		Query:           task.Query,
		Body:            task.Body,
		Form:            task.Form,
		Expect:          task.Expect,
		ResponseFile:    task.ResponseFile,
		S3Read:          task.S3Read,
		FollowRedirects: task.FollowRedirects,
		Checksum:        task.Checksum,
		Check:           task.Check,

		// Cast step and session action fields.
		Mode:        task.Mode,
		Shell:       task.Shell,
		ShellInit:   task.ShellInit,
		WriteRate:   task.WriteRate,
		KeyInterval: task.KeyInterval,
		Jitter:      task.Jitter,
		Cursor:      task.Cursor,
		CursorSet:   task.CursorSet,
		Text:        task.Text,
		Regex:       task.Regex,
		Key:         task.Key,
		Duration:    task.Duration,
		Interval:    task.Interval,
		Repeat:      task.Repeat,
		Defaults:    task.Defaults,

		// Container step fields.
		Action:           task.Action,
		Build:            task.Build,
		Push:             task.Push,
		Run:              task.Run,
		Inspect:          task.Inspect,
		RuntimeAutoStart: task.RuntimeAutoStart,
		Provider:         task.Provider,
		Container:        task.Container,

		// Archive step fields.
		Format:      task.Format,
		Destination: task.Destination,
		Subpath:     task.Subpath,
		Include:     task.Include,
		Exclude:     task.Exclude,
		Mtime:       task.Mtime,

		// Artifact step fields.
		Repository:     task.Repository,
		ArtifactName:   task.ArtifactName,
		Version:        task.Version,
		ArtifactKind:   task.ArtifactKind,
		Force:          task.Force,
		ArtifactDryRun: task.ArtifactDryRun,
		Metadata:       task.Metadata,
		Labels:         task.Labels,
		Readme:         task.Readme,
		Changelog:      task.Changelog,
		Ref:            task.Ref,
		From:           task.From,
		To:             task.To,
		Document:       task.Document,
		SearchQuery:    task.SearchQuery,
		Refresh:        task.Refresh,

		// S3 upload step fields.
		Target: task.Target,

		// Require step fields.
		Tools: task.Tools,
		Files: task.Files,
		Dirs:  task.Dirs,
		Hint:  task.Hint,

		Inputs:        task.Inputs,
		Artifacts:     task.Artifacts,
		Preconditions: task.Preconditions,

		Outputs: task.Outputs,

		// Show configuration.
		Show: task.Show,

		// Control step fields for parallel, matrix, and test groups.
		Steps:           task.Steps,
		MaxConcurrency:  task.MaxConcurrency,
		Matrix:          task.Matrix,
		Fail:            task.Fail,
		BackgroundAsync: task.BackgroundAsync,
		For:             task.For,
		Ready:           task.Ready,

		DryRun: task.DryRun,
	}
}

// TaskFromWorkflowStep creates a Task from a WorkflowStep.
//
//nolint:funlen,revive // Compatibility conversion must remain an explicit field-by-field mapping.
func TaskFromWorkflowStep(step *WorkflowStep) Task {
	return Task{
		// Core fields.
		Name:             step.Name,
		Command:          step.Command,
		Script:           step.Script,
		Interpreter:      step.Interpreter,
		ScriptSource:     step.ScriptSource,
		LiteralFields:    step.LiteralFields,
		Type:             step.Type,
		Stack:            step.Stack,
		WorkingDirectory: step.WorkingDirectory,
		Retry:            step.Retry,
		Identity:         step.Identity,
		Needs:            step.Needs,
		When:             step.When,
		Continue:         step.Continue,
		Interactive:      step.Interactive,
		Tty:              step.Tty,
		LoadError:        step.LoadError,
		Timeout:          step.Timeout,

		// Interactive step fields.
		Prompt:         step.Prompt,
		SimulatePrompt: step.SimulatePrompt,
		Options:        step.Options,
		Default:        step.Default,
		Placeholder:    step.Placeholder,
		Password:       step.Password,
		Multiple:       step.Multiple,
		Limit:          step.Limit,

		// Output/UI step fields.
		Content:   step.Content,
		Title:     step.Title,
		Data:      step.Data,
		Columns:   step.Columns,
		Separator: step.Separator,

		// File picker fields.
		Path:       step.Path,
		Source:     step.Source,
		Reset:      step.Reset,
		Extensions: step.Extensions,

		// Display configuration.
		Output:         step.Output,
		CastOutput:     step.CastOutput,
		ParallelOutput: step.ParallelOutput,
		Height:         step.Height,
		Viewport:       step.Viewport,
		Count:          step.Count,

		// Style step fields.
		Foreground:       step.Foreground,
		Background:       step.Background,
		Border:           step.Border,
		BorderForeground: step.BorderForeground,
		BorderBackground: step.BorderBackground,
		Padding:          step.Padding,
		Margin:           step.Margin,
		Width:            step.Width,
		Align:            step.Align,
		Bold:             step.Bold,
		Italic:           step.Italic,
		Underline:        step.Underline,
		Strikethrough:    step.Strikethrough,
		Faint:            step.Faint,
		Markdown:         step.Markdown,

		// Log step fields.
		Level:  step.Level,
		Fields: step.Fields,

		// Say step fields.
		Voice: step.Voice,
		Rate:  step.Rate,
		Print: step.Print,

		// Environment variables.
		Env: step.Env,

		// Env step type fields.
		Vars:   step.Vars,
		Export: step.Export,

		// Exit step type fields.
		Code: step.Code,

		// HTTP step type fields.
		URL:             step.URL,
		Method:          step.Method,
		Headers:         step.Headers,
		Query:           step.Query,
		Body:            step.Body,
		Form:            step.Form,
		Expect:          step.Expect,
		ResponseFile:    step.ResponseFile,
		S3Read:          step.S3Read,
		FollowRedirects: step.FollowRedirects,
		Checksum:        step.Checksum,
		Check:           step.Check,

		// Cast step and session action fields.
		Mode:        step.Mode,
		Shell:       step.Shell,
		ShellInit:   step.ShellInit,
		WriteRate:   step.WriteRate,
		KeyInterval: step.KeyInterval,
		Jitter:      step.Jitter,
		Cursor:      step.Cursor,
		CursorSet:   step.CursorSet,
		Text:        step.Text,
		Regex:       step.Regex,
		Key:         step.Key,
		Duration:    step.Duration,
		Interval:    step.Interval,
		Repeat:      step.Repeat,
		Defaults:    step.Defaults,

		// Container step fields.
		Action:           step.Action,
		Build:            step.Build,
		Push:             step.Push,
		Run:              step.Run,
		Inspect:          step.Inspect,
		RuntimeAutoStart: step.RuntimeAutoStart,
		Provider:         step.Provider,
		Container:        step.Container,

		// Archive step fields.
		Format:      step.Format,
		Destination: step.Destination,
		Subpath:     step.Subpath,
		Include:     step.Include,
		Exclude:     step.Exclude,
		Mtime:       step.Mtime,

		// Artifact step fields.
		Repository:     step.Repository,
		ArtifactName:   step.ArtifactName,
		Version:        step.Version,
		ArtifactKind:   step.ArtifactKind,
		Force:          step.Force,
		ArtifactDryRun: step.ArtifactDryRun,
		Metadata:       step.Metadata,
		Labels:         step.Labels,
		Readme:         step.Readme,
		Changelog:      step.Changelog,
		Ref:            step.Ref,
		From:           step.From,
		To:             step.To,
		Document:       step.Document,
		SearchQuery:    step.SearchQuery,
		Refresh:        step.Refresh,

		// S3 upload step fields.
		Target: step.Target,

		// Require step fields.
		Tools: step.Tools,
		Files: step.Files,
		Dirs:  step.Dirs,
		Hint:  step.Hint,

		Inputs:        step.Inputs,
		Artifacts:     step.Artifacts,
		Preconditions: step.Preconditions,

		Outputs: step.Outputs,

		// Show configuration.
		Show: step.Show,

		// Control step fields for parallel, matrix, and test groups.
		Steps:           step.Steps,
		MaxConcurrency:  step.MaxConcurrency,
		Matrix:          step.Matrix,
		Fail:            step.Fail,
		BackgroundAsync: step.BackgroundAsync,
		For:             step.For,
		Ready:           step.Ready,

		DryRun: step.DryRun,
	}
}

// TasksDecodeHook is a mapstructure decode hook that handles flexible Tasks parsing.
// It converts both string elements and map elements in a slice to Tasks.
// This hook should be used when unmarshaling configuration that contains Tasks fields.
func TasksDecodeHook(strict ...bool) mapstructure.DecodeHookFunc {
	return func(f reflect.Type, t reflect.Type, data any) (any, error) {
		// Only handle conversion to Tasks type.
		if t != reflect.TypeOf(Tasks{}) {
			return data, nil
		}

		// Input must be a slice.
		if f.Kind() != reflect.Slice {
			return data, nil
		}

		slice, ok := sliceToAny(data)
		if !ok {
			return data, nil
		}

		return decodeTasksFromSlice(slice, strict...), nil
	}
}

// WorkflowStepDecodeHook normalizes polymorphic workflow step maps before
// mapstructure decodes them into WorkflowStep values.
func WorkflowStepDecodeHook() mapstructure.DecodeHookFunc {
	workflowStepType := reflect.TypeOf(WorkflowStep{})
	workflowStepsType := reflect.TypeOf([]WorkflowStep{})

	return func(f reflect.Type, t reflect.Type, data any) (any, error) {
		switch t {
		case workflowStepType:
			if f.Kind() != reflect.Map {
				return data, nil
			}
			stepMap, ok := stringifyTaskMap(data)
			if !ok {
				return data, nil
			}
			return normalizeWorkflowStepMap(stepMap)
		case workflowStepsType:
			if f.Kind() != reflect.Slice {
				return data, nil
			}
			return normalizeWorkflowStepMaps(data)
		default:
			return data, nil
		}
	}
}

func sliceToAny(data any) ([]any, bool) {
	if slice, ok := data.([]any); ok {
		return slice, true
	}
	rv := reflect.ValueOf(data)
	if !rv.IsValid() || rv.Kind() != reflect.Slice {
		return nil, false
	}
	slice := make([]any, rv.Len())
	for i := range slice {
		slice[i] = rv.Index(i).Interface()
	}
	return slice, true
}

// decodeTasksFromSlice converts a slice of interface{} values into Tasks.
// Each element can be either a string (simple syntax) or a map (structured syntax).
func decodeTasksFromSlice(slice []any, strict ...bool) Tasks {
	tasks := make(Tasks, 0, len(slice))
	for i, item := range slice {
		task, err := decodeTaskItem(item, i, strict...)
		if err != nil {
			// A step that cannot be decoded must not fail config loading for every command. Keep a
			// placeholder that records the error; the command's registrar and the step executor
			// report it when the command or step is used.
			task = Task{Name: taskItemName(item), Type: TaskTypeShell, LoadError: err}
		}
		tasks = append(tasks, task)
	}
	return tasks
}

// decodeTaskItem converts a single item (string or map) into a Task.
func decodeTaskItem(item any, index int, strict ...bool) (Task, error) {
	switch v := item.(type) {
	case string:
		// Simple string syntax: "echo hello" -> shell command.
		return Task{Command: v, Type: TaskTypeShell}, nil
	case map[string]any:
		return decodeTaskFromMap(v, index, strict...)
	default:
		if taskMap, ok := stringifyTaskMap(v); ok {
			return decodeTaskFromMap(taskMap, index, strict...)
		}
		return Task{}, fmt.Errorf("%w at index %d: got %T (expected string or map)", ErrTaskUnexpectedNodeKind, index, item)
	}
}

// decodeTaskFromMap decodes a map into a Task using mapstructure.
func decodeTaskFromMap(m map[string]any, index int, strict ...bool) (Task, error) {
	var task Task
	// An unknown retry key must not fail config loading, which would take down every command, so the
	// error is kept on the task and reported when the command or step is registered or run.
	retryErr := validateRetryMapValue(m["retry"])
	m, err := normalizeTaskMap(m, &task, index)
	if err != nil {
		return Task{}, err
	}

	// `with:` is polymorphic -- decoded into Build/Run/Push/Inspect for
	// `type: container` steps, or the generic With map otherwise -- exactly
	// as Task.UnmarshalYAML's applyStepPolymorphicNodes handles it for a step
	// loaded directly from a workflow YAML file. This mapstructure-based
	// decode path (used for custom commands merged into atmos.yaml's Viper
	// config tree) never invokes that yaml.Unmarshaler method, so it must
	// pull `with:` out and replay the same polymorphic decode explicitly.
	// Without this, `with:` only reaches the plain mapstructure struct
	// decode below (which has no notion of the polymorphism) and
	// Build/Run/Push/Inspect stay nil regardless of what `with:` contains.
	// withoutTaskMapKey copies m rather than mutating it in place: the normalize* calls
	// above all return m unchanged (not a copy) when a task has no structured
	// output/prompt/steps to normalize -- the common case -- so m can still be the
	// caller's own map (e.g. Viper's live merged config tree). delete(m, ...) here would
	// then remove "with"/"container" from that shared map, losing the override for any
	// later decode of the same configuration.
	polymorphic := m
	if _, hasWith := m["with"]; hasWith {
		m = withoutTaskMapKey(m, "with")
	}

	// `container:` is likewise polymorphic (a mapping config, or a bare
	// `false` to opt a step out of an ambient container sandbox) and relies
	// on WorkflowContainer.UnmarshalYAML (workflow.go), which is only ever
	// invoked by go-yaml's node.Decode -- never by mapstructure. Left in
	// place, mapstructure either errors outright on the boolean form
	// ("'container' expected a map or struct, got bool"), breaking the
	// entire atmos.yaml load for every command, or -- for the mapping form --
	// silently decodes the struct fields without ever setting Enabled,
	// which happens to look fine but only by accident of shared field
	// names; it must go through the same typed decode as the workflow-file
	// path so the two can't drift apart. Pull it out for the same reason
	// `with:` is pulled out above.
	if _, hasContainer := m["container"]; hasContainer {
		m = withoutTaskMapKey(m, "container")
	}

	if err := decodeTaskFields(m, &task, index, retryErr, strict...); err != nil {
		return Task{}, err
	}

	if err := applyTaskPolymorphicMap(polymorphic, &task, index); err != nil {
		return Task{}, err
	}

	return task, nil
}

// applyTaskPolymorphicMap decodes fields whose YAML forms need custom handling.
func applyTaskPolymorphicMap(m map[string]any, task *Task, index int) error {
	if withValue, hasWith := m["with"]; hasWith {
		if err := decodeStepWithFromMapValue(withValue, task.Type, task.Action, &stepPolyTargets{
			generic:   &task.With,
			container: containerActionTargets{Build: &task.Build, Run: &task.Run, Push: &task.Push, Inspect: &task.Inspect},
		}); err != nil {
			return fmt.Errorf("%w: failed to decode task with-block at index %d: %w", ErrWorkflowControlStepInvalid, index, err)
		}
	}

	if containerValue, hasContainer := m["container"]; hasContainer {
		container, err := decodeTaskContainerFromMapValue(containerValue)
		if err != nil {
			return fmt.Errorf("%w: failed to decode task container-block at index %d: %w", ErrInvalidWorkflowContainer, index, err)
		}
		task.Container = container
	}
	return nil
}

// normalizeTaskMap prepares structured output, prompts, and nested steps.
func normalizeTaskMap(m map[string]any, task *Task, index int) (map[string]any, error) {
	m = normalizeSearchQueryMap(m)
	m, err := normalizeTaskOutputMap(m, task)
	if err != nil {
		return nil, fmt.Errorf("failed to decode task output at index %d: %w", index, err)
	}
	m, err = normalizeTaskPromptMap(m, task)
	if err != nil {
		return nil, fmt.Errorf("failed to decode task prompt at index %d: %w", index, err)
	}
	m, err = normalizeTaskStepsMap(m)
	if err != nil {
		return nil, fmt.Errorf("failed to decode task steps at index %d: %w", index, err)
	}
	return normalizeExpectValue(normalizeReadyValue(m)), nil
}

// decodeTaskFields decodes ordinary fields and keeps validation failures local to the task.
func decodeTaskFields(m map[string]any, task *Task, index int, retryErr error, strict ...bool) error {
	var decodeMetadata mapstructure.Metadata
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           task,
		TagName:          "mapstructure",
		WeaklyTypedInput: true,
		Metadata:         &decodeMetadata,
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			duration.DecodeHook(),
			ConditionDecodeHook(strict...),
			WorkflowStepDecodeHook(),
		),
	})
	if err != nil {
		return fmt.Errorf("failed to create decoder for task at index %d: %w", index, err)
	}
	if err := decoder.Decode(m); err != nil {
		return fmt.Errorf("failed to decode task at index %d: %w", index, err)
	}
	task.CursorSet = task.CursorSet || mapHasKey(m, "cursor")
	if retryErr != nil {
		task.LoadError = fmt.Errorf("step at index %d: %w", index, retryErr)
	} else if unknown := unknownTaskKeys(decodeMetadata.Unused); len(unknown) > 0 {
		// A misspelled field (for example `scritp:`) would otherwise be dropped silently.
		task.LoadError = fmt.Errorf("step at index %d: %w %q (check the spelling against the step fields)", index, ErrTaskUnknownField, unknown[0])
	}
	// Default type to TaskTypeShell if not specified.
	if task.Type == "" {
		task.Type = TaskTypeShell
	}
	return nil
}

// decodeStepWithFromMapValue applies the same `with:` polymorphic decode as
// decodeStepWith (see workflow.go), but starting from a plain Go value
// (as produced by mapstructure/Viper's merged config tree) instead of a
// *yaml.Node. It round-trips the value through YAML so both the direct
// workflow-file path (yaml.Node.Decode -> UnmarshalYAML) and this
// mapstructure-based path share one implementation of the with:->Build/
// Run/Push/Inspect promotion and can't drift apart.
func decodeStepWithFromMapValue(withValue any, stepType, action string, t *stepPolyTargets) error {
	node, err := yamlNodeFromMapValue(withValue)
	if err != nil {
		return err
	}
	return decodeStepWith(node, stepType, action, t)
}

// decodeTaskContainerFromMapValue applies the same `container:` polymorphic
// decode WorkflowContainer.UnmarshalYAML performs (workflow.go) -- a mapping
// config, or a bare boolean opt-out -- but starting from a plain Go value
// instead of a *yaml.Node, reusing the same round-trip yamlNodeFromMapValue
// uses for `with:` so both `with:` and `container:` share one YAML
// round-trip implementation and the workflow-file and custom-command paths
// can't drift apart.
func decodeTaskContainerFromMapValue(containerValue any) (*WorkflowContainer, error) {
	node, err := yamlNodeFromMapValue(containerValue)
	if err != nil {
		return nil, err
	}
	var container WorkflowContainer
	if err := container.UnmarshalYAML(node); err != nil {
		return nil, err
	}
	return &container, nil
}

// yamlNodeFromMapValue round-trips a plain Go value (as produced by
// mapstructure/Viper's merged config tree) through YAML marshal/unmarshal
// into a *yaml.Node, so callers can reuse a `yaml.Unmarshaler` implementation
// (e.g. decodeStepWith, WorkflowContainer.UnmarshalYAML) that only mapstructure's
// caller-side code, not mapstructure itself, ever invokes.
func yamlNodeFromMapValue(value any) (*yaml.Node, error) {
	valueBytes, err := yaml.Marshal(value)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(valueBytes, &doc); err != nil {
		return nil, err
	}
	node := &doc
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		node = doc.Content[0]
	}
	return node, nil
}

func normalizeTaskStepsMap(m map[string]any) (map[string]any, error) {
	steps, ok := m[taskMapKeySteps]
	if !ok {
		return m, nil
	}
	normalized, err := normalizeWorkflowStepMaps(steps)
	if err != nil {
		return nil, err
	}
	copied := make(map[string]any, len(m))
	for key, val := range m {
		copied[key] = val
	}
	copied[taskMapKeySteps] = normalized
	return copied, nil
}

func normalizeWorkflowStepMaps(value any) (any, error) {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() || rv.Kind() != reflect.Slice {
		return value, nil
	}
	normalized := make([]any, rv.Len())
	for i := range normalized {
		item := rv.Index(i).Interface()
		stepMap, ok := stringifyTaskMap(item)
		if !ok {
			normalized[i] = item
			continue
		}
		normalizedStep, err := normalizeWorkflowStepMap(stepMap)
		if err != nil {
			return nil, err
		}
		normalized[i] = normalizedStep
	}
	return normalized, nil
}

func stringifyTaskMap(item any) (map[string]any, bool) {
	switch v := item.(type) {
	case map[string]any:
		return v, true
	case map[any]any:
		converted := make(map[string]any, len(v))
		for key, val := range v {
			converted[fmt.Sprint(key)] = val
		}
		return converted, true
	default:
		return nil, false
	}
}

func normalizeWorkflowStepMap(m map[string]any) (map[string]any, error) {
	copied := make(map[string]any, len(m))
	for key, val := range normalizeSearchQueryMap(m) {
		copied[key] = val
	}
	if mapHasKey(copied, "cursor") {
		copied["cursor_set"] = true
	}
	if prompt, ok := copied[taskMapKeyPrompt]; ok {
		switch v := prompt.(type) {
		case string:
		default:
			promptMap, ok := stringifyTaskMap(v)
			if !ok {
				break
			}
			if copied["type"] != TaskTypeSimulate {
				return nil, fmt.Errorf("%w: structured prompt is supported only for type %q", ErrWorkflowControlStepInvalid, TaskTypeSimulate)
			}
			copied["simulate_prompt"] = promptMap
			delete(copied, taskMapKeyPrompt)
		}
	}
	if steps, ok := copied[taskMapKeySteps]; ok {
		normalizedSteps, err := normalizeWorkflowStepMaps(steps)
		if err != nil {
			return nil, err
		}
		copied[taskMapKeySteps] = normalizedSteps
	}
	return normalizeExpectValue(normalizeReadyValue(copied)), nil
}

func normalizeTaskPromptMap(m map[string]any, task *Task) (map[string]any, error) {
	prompt, ok := m[taskMapKeyPrompt]
	if !ok {
		return m, nil
	}
	switch v := prompt.(type) {
	case string:
		return m, nil
	default:
		promptMap, ok := stringifyTaskMap(v)
		if !ok {
			return m, nil
		}
		if m["type"] != TaskTypeSimulate {
			return nil, fmt.Errorf("%w: structured prompt is supported only for type %q", ErrWorkflowControlStepInvalid, TaskTypeSimulate)
		}
		var cfg SimulatePrompt
		decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
			Result:           &cfg,
			TagName:          "mapstructure",
			WeaklyTypedInput: true,
		})
		if err != nil {
			return nil, err
		}
		if err := decoder.Decode(promptMap); err != nil {
			return nil, err
		}
		task.SimulatePrompt = &cfg
		copied := make(map[string]any, len(m)-1)
		for key, val := range m {
			if key == taskMapKeyPrompt {
				continue
			}
			copied[key] = val
		}
		return copied, nil
	}
}

func normalizeTaskOutputMap(m map[string]any, task *Task) (map[string]any, error) {
	output, ok := m["output"]
	if !ok {
		return m, nil
	}
	switch v := output.(type) {
	case string:
		return m, nil
	case map[string]any:
		return normalizeStructuredTaskOutput(m, task, v)
	default:
		return m, nil
	}
}

func normalizeStructuredTaskOutput(m map[string]any, task *Task, output map[string]any) (map[string]any, error) {
	if m["type"] == TaskTypeCast {
		return normalizeCastTaskOutput(m, task, output)
	}
	return normalizeParallelTaskOutput(m, task, output)
}

func normalizeCastTaskOutput(m map[string]any, task *Task, output map[string]any) (map[string]any, error) {
	var cfg CastOutput
	if err := decodeTaskOutput(output, &cfg); err != nil {
		return nil, err
	}
	task.CastOutput = &cfg
	task.Output = cfg.Mode
	return withoutTaskMapKey(m, "output"), nil
}

func normalizeParallelTaskOutput(m map[string]any, task *Task, output map[string]any) (map[string]any, error) {
	var cfg ParallelOutputConfig
	if err := decodeTaskOutput(output, &cfg); err != nil {
		return nil, err
	}
	task.Output = cfg.Mode
	task.ParallelOutput = &cfg
	return withoutTaskMapKey(m, "output"), nil
}

func decodeTaskOutput(input map[string]any, output any) error {
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           output,
		TagName:          "mapstructure",
		WeaklyTypedInput: true,
	})
	if err != nil {
		return fmt.Errorf("failed to create decoder: %w", err)
	}
	if err := decoder.Decode(input); err != nil {
		return fmt.Errorf("failed to decode task output: %w", err)
	}
	return nil
}

func withoutTaskMapKey(m map[string]any, key string) map[string]any {
	copied := make(map[string]any, len(m)-1)
	for mapKey, value := range m {
		if mapKey != key {
			copied[mapKey] = value
		}
	}
	return copied
}

// LoadError returns the first problem recorded while decoding the tasks from the merged
// configuration, or nil when every task decoded cleanly.
func (t Tasks) LoadError() error {
	for i := range t {
		if t[i].LoadError != nil {
			return t[i].LoadError
		}
		if err := WorkflowSteps(t[i].Steps).LoadError(); err != nil {
			return err
		}
	}
	return nil
}

// WorkflowSteps is a list of workflow steps, for helpers that apply to a whole list.
type WorkflowSteps []WorkflowStep

// LoadError returns the first problem recorded while decoding the steps, or nil.
func (s WorkflowSteps) LoadError() error {
	for i := range s {
		if s[i].LoadError != nil {
			return s[i].LoadError
		}
		if err := WorkflowSteps(s[i].Steps).LoadError(); err != nil {
			return err
		}
	}
	return nil
}

// taskItemName returns the `name` of a raw task item when it has one, so a placeholder for a task
// that failed to decode still identifies it.
func taskItemName(item any) string {
	m, ok := stringifyTaskMap(item)
	if !ok {
		return ""
	}
	name, _ := m["name"].(string)
	return name
}

// unknownTaskKeys returns the keys mapstructure did not map onto Task, sorted. Keys that are
// handled outside the struct decode (the polymorphic `with` and `container` blocks) are removed
// from the map before decoding, so anything left is a field the step does not have.
func unknownTaskKeys(unused []string) []string {
	keys := append([]string(nil), unused...)
	sort.Strings(keys)
	return keys
}
