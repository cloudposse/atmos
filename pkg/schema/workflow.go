package schema

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// DescribeWorkflowsItem represents a workflow item in the describe workflows output.
type DescribeWorkflowsItem struct {
	File     string `yaml:"file" json:"file" mapstructure:"file"`
	Workflow string `yaml:"workflow" json:"workflow" mapstructure:"workflow"`
}

// ViewportConfig configures viewport display settings.
type ViewportConfig struct {
	Padding int `yaml:"padding,omitempty" json:"padding,omitempty" mapstructure:"padding" jsonschema:"minimum=0"` // Horizontal padding on each side, in columns.
	Height  int `yaml:"height,omitempty" json:"height,omitempty" mapstructure:"height"`                           // Lines.
	Width   int `yaml:"width,omitempty" json:"width,omitempty" mapstructure:"width"`                              // Columns.
}

// ShowConfig configures automatic display features for workflows.
// All fields use *bool to enable tri-state logic: nil (inherit), true, false.
// This allows step-level settings to override workflow-level defaults via deep merge.
type ShowConfig struct {
	// Header auto-displays workflow description as styled header before first step.
	Header *bool `yaml:"header,omitempty" json:"header,omitempty" mapstructure:"header"`
	// Flags displays workflow-level flag values under header (e.g., "stack: dev").
	Flags *bool `yaml:"flags,omitempty" json:"flags,omitempty" mapstructure:"flags"`
	// Command shows step command before execution (with $ prefix).
	Command *bool `yaml:"command,omitempty" json:"command,omitempty" mapstructure:"command"`
	// Count shows step count prefix (e.g., "[1/3]").
	Count *bool `yaml:"count,omitempty" json:"count,omitempty" mapstructure:"count"`
	// Progress shows progress bar pinned to bottom (Docker-build style, TTY only).
	Progress *bool `yaml:"progress,omitempty" json:"progress,omitempty" mapstructure:"progress"`
	// Labels shows step boundary labels and completion/failure footers.
	Labels *bool `yaml:"labels,omitempty" json:"labels,omitempty" mapstructure:"labels"`
}

// SimulatePrompt configures the rendered prompt for cast simulation steps.
type SimulatePrompt struct {
	Text  string `yaml:"text,omitempty" json:"text,omitempty" mapstructure:"text"`
	Style string `yaml:"style,omitempty" json:"style,omitempty" mapstructure:"style"`
}

// CastDefaults configures defaults applied to child steps inside a cast step.
type CastDefaults struct {
	Cast     *CastRecordingDefaults `yaml:"cast,omitempty" json:"cast,omitempty" mapstructure:"cast"`
	Simulate *CastSimulateDefaults  `yaml:"simulate,omitempty" json:"simulate,omitempty" mapstructure:"simulate"`
}

// CastRecordingDefaults configures defaults for the cast recording itself.
type CastRecordingDefaults struct {
	Rate   string `yaml:"rate,omitempty" json:"rate,omitempty" mapstructure:"rate"`
	Width  int    `yaml:"width,omitempty" json:"width,omitempty" mapstructure:"width"`
	Height int    `yaml:"height,omitempty" json:"height,omitempty" mapstructure:"height"`
}

// CastSimulateDefaults configures defaults for direct child type: simulate steps.
type CastSimulateDefaults struct {
	Mode     string          `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	Cursor   *bool           `yaml:"cursor,omitempty" json:"cursor,omitempty" mapstructure:"cursor"`
	Prompt   *SimulatePrompt `yaml:"prompt,omitempty" json:"prompt,omitempty" mapstructure:"prompt"`
	Rate     string          `yaml:"rate,omitempty" json:"rate,omitempty" mapstructure:"rate"`
	Jitter   float64         `yaml:"jitter,omitempty" json:"jitter,omitempty" mapstructure:"jitter"`
	Duration string          `yaml:"duration,omitempty" json:"duration,omitempty" mapstructure:"duration"`
	Interval string          `yaml:"interval,omitempty" json:"interval,omitempty" mapstructure:"interval"`
}

// ParallelFailConfig configures failure behavior for parallel, matrix, and test steps.
type ParallelFailConfig struct {
	Mode        string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	MaxFailures int    `yaml:"max_failures,omitempty" json:"max_failures,omitempty" mapstructure:"max_failures"`
}

// ParallelOutputConfig configures parent-owned output rendering for parallel and matrix steps.
type ParallelOutputConfig struct {
	Mode        string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	Order       string `yaml:"order,omitempty" json:"order,omitempty" mapstructure:"order"`
	ShowSummary *bool  `yaml:"show_summary,omitempty" json:"show_summary,omitempty" mapstructure:"show_summary"`
	Prefix      string `yaml:"prefix,omitempty" json:"prefix,omitempty" mapstructure:"prefix"`
}

// WorkflowStep represents a single step in a workflow.
type WorkflowStep struct {
	// Existing fields.
	Name             string       `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	Command          string       `yaml:"command" json:"command" mapstructure:"command"`
	Script           string       `yaml:"script,omitempty" json:"script,omitempty" mapstructure:"script"`                // Inline script body for type: script. Mutually exclusive with source.
	Interpreter      string       `yaml:"interpreter,omitempty" json:"interpreter,omitempty" mapstructure:"interpreter"` // Script interpreter for type: script. Inferred from the extension of source when omitted.
	Stack            string       `yaml:"stack,omitempty" json:"stack,omitempty" mapstructure:"stack"`
	Type             string       `yaml:"type,omitempty" json:"type,omitempty" mapstructure:"type"`
	WorkingDirectory string       `yaml:"working_directory,omitempty" json:"working_directory,omitempty" mapstructure:"working_directory"`
	Retry            *RetryConfig `yaml:"retry,omitempty" json:"retry,omitempty" mapstructure:"retry"`
	Identity         string       `yaml:"identity,omitempty" json:"identity,omitempty" mapstructure:"identity"`
	Needs            []string     `yaml:"needs,omitempty" json:"needs,omitempty" mapstructure:"needs"`
	When             Condition    `yaml:"when,omitempty" json:"when,omitempty" mapstructure:"when"`

	// ScriptEnv preserves explicitly declared script inputs when a runner merges process env.
	ScriptEnv map[string]string `yaml:"-" json:"-" mapstructure:"-"`
	// ScriptProcessOverrides preserves command-level env precedence for component processes.
	ScriptProcessOverrides map[string]string `yaml:"-" json:"-" mapstructure:"-"`
	// ScriptSource is the absolute path of the file the script body was read from (a local
	// !include or !include.raw). It is set by the loaders, never by users, and anchors the
	// script's load() calls and tracebacks. The mapstructure key carries it through merged
	// custom command configuration; it has no YAML or JSON key.
	ScriptSource string `yaml:"-" json:"-" mapstructure:"script_source"`
	// LiteralFields lists the fields of this step that were written with the !literal tag: "script",
	// "command", "interpreter", "working_directory", and "env.NAME" for an individual env value.
	// The runner uses those fields exactly as written and never renders them as templates. It is
	// set by the loaders, never by users. The mapstructure key carries it through merged custom
	// command configuration; it has no YAML or JSON key.
	LiteralFields []string `yaml:"-" json:"-" mapstructure:"literal_fields"`

	// Continue controls whether a failure of this step is forgiven: subsequent steps still run
	// and the overall workflow exit status is unaffected (like GitHub Actions'
	// continue-on-error). Evaluated against this step's own outcome after it runs, unlike When
	// (evaluated before, against the running status). Unset means no forgiveness (today's
	// fail-stop behavior, unchanged).
	Continue Condition `yaml:"continue,omitempty" json:"continue,omitempty" mapstructure:"continue"`
	// LoadError records a decode problem that must not fail config loading (see Task.LoadError). The
	// step executor reports it. It has no YAML, JSON, or mapstructure key.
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
	Output         string                `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`       // Output mode: viewport, raw, log, none; test groups use failures (default) or all.
	CastOutput     *CastOutput           `yaml:"-" json:"cast_output,omitempty" mapstructure:"cast_output"`            // Structured output for cast artifacts.
	ParallelOutput *ParallelOutputConfig `yaml:"-" json:"parallel_output,omitempty" mapstructure:"parallel_output"`    // Structured output for parallel/matrix.
	Height         int                   `yaml:"height,omitempty" json:"height,omitempty" mapstructure:"height"`       // Height for write type (editor lines).
	Viewport       *ViewportConfig       `yaml:"viewport,omitempty" json:"viewport,omitempty" mapstructure:"viewport"` // Viewport settings for output mode.
	Timeout        string                `yaml:"timeout,omitempty" json:"timeout,omitempty" mapstructure:"timeout"`    // Timeout duration.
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
	Voice []string `yaml:"voice,omitempty" json:"voice,omitempty" mapstructure:"voice"` // Ordered voice candidates; first one installed on the host wins (CSS font-family style).
	Rate  string   `yaml:"rate,omitempty" json:"rate,omitempty" mapstructure:"rate"`    // Speech rate: slow, normal, fast.
	Print string   `yaml:"print,omitempty" json:"print,omitempty" mapstructure:"print"` // Print policy: fallback (default), always, never.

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

	// TapeExpanded distinguishes generated children from explicitly supplied steps during repeated validation.
	TapeExpanded bool `yaml:"-" json:"-" mapstructure:"-"`

	// Cast step and session action fields.
	Mode        string        `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`                         // Cast mode: steps or session.
	Tape        string        `yaml:"tape,omitempty" json:"tape,omitempty" mapstructure:"tape"`                         // Inline VHS-dialect tape script interpreted at Execute time. Mutually exclusive with source and with steps.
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
	// Action selects the container verb; the action's parameters are supplied under
	// the single `with:` key (GitHub Actions `uses`/`with` style). Build/Push/Run/Inspect
	// are populated from `with:` by UnmarshalYAML based on Action, so they carry no YAML key.
	//
	// Only cross-cutting execution modifiers stay top-level (provider, runtime_auto_start,
	// runtime, container). All action parameters — image, command, ports, mounts,
	// healthcheck, etc. — live under `with:` (decoded into Build/Run/Push/Inspect).
	Action           string                  `yaml:"action,omitempty" json:"action,omitempty" mapstructure:"action"` // build, push, run, inspect.
	Build            *ContainerBuildStep     `yaml:"-" json:"build,omitempty" mapstructure:"build"`
	Push             *ContainerPushStep      `yaml:"-" json:"push,omitempty" mapstructure:"push"`
	Run              *ContainerRunStep       `yaml:"-" json:"run,omitempty" mapstructure:"run"`
	Inspect          *ContainerInspectStep   `yaml:"-" json:"inspect,omitempty" mapstructure:"inspect"`
	RuntimeAutoStart bool                    `yaml:"runtime_auto_start,omitempty" json:"runtime_auto_start,omitempty" mapstructure:"runtime_auto_start"`
	Runtime          *ContainerRuntimeConfig `yaml:"runtime,omitempty" json:"runtime,omitempty" mapstructure:"runtime"`       // Inline per-step runtime block (e.g. runtime.host for Docker-out-of-Docker).
	Provider         string                  `yaml:"provider,omitempty" json:"provider,omitempty" mapstructure:"provider"`    // auto, docker, podman, or empty for auto-detect.
	Container        *WorkflowContainer      `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"` // Workflow container override or false to run on host.

	// Emulator step fields.
	Component string `yaml:"component,omitempty" json:"component,omitempty" mapstructure:"component"` // Emulator component name to operate on (emulator step type).
	Ephemeral bool   `yaml:"ephemeral,omitempty" json:"ephemeral,omitempty" mapstructure:"ephemeral"` // Run the emulator without persistence for this step (emulator step type).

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

	// JUnit step fields.
	Files []string `yaml:"files,omitempty" json:"files,omitempty" mapstructure:"files"` // Glob(s) of JUnit XML files to summarize/annotate (junit step type).

	// Require step type fields (type: require; also accepts the alias type: assert).
	// The step is a read-only preconditions gate: it never mutates PATH or the environment.
	Tools []string `yaml:"tools,omitempty" json:"tools,omitempty" mapstructure:"tools"` // Executables that must be found on PATH (supports templates).
	Dirs  []string `yaml:"dirs,omitempty" json:"dirs,omitempty" mapstructure:"dirs"`    // Directories that must exist (supports templates).
	Hint  string   `yaml:"hint,omitempty" json:"hint,omitempty" mapstructure:"hint"`    // Extra remediation note appended to the failure error (supports templates).

	// Inputs declares this step's freshness sources. See pkg/schema/task.go's Inputs type and
	// pkg/runner/freshness.
	Inputs *Inputs `yaml:"inputs,omitempty" json:"inputs,omitempty" mapstructure:"inputs"`

	// Artifacts declares this step's expected output files -- a sibling of Inputs, not nested
	// inside it. See pkg/schema/task.go's Artifacts type.
	Artifacts *Artifacts `yaml:"artifacts,omitempty" json:"artifacts,omitempty" mapstructure:"artifacts"`

	// Preconditions declares tools that must already be on PATH for this step to be considered
	// already satisfied. See pkg/schema/task.go's Preconditions type.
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

	// BackgroundAsync marks a container step to run asynchronously: the step starts and the
	// workflow continues to the next step while Atmos supervises it. Decoded from a
	// boolean-valued `background:` key (see UnmarshalYAML); a string-valued `background:`
	// sets the style color instead. In v1 the validator accepts `background: true` only
	// on `type: container` steps.
	BackgroundAsync bool `yaml:"-" json:"background_async,omitempty" mapstructure:"background_async"`
	// Ready is the readiness check of a `background: true` shell step: a pattern matched against
	// the combined output, or a mapping of stdout/stderr/output to patterns. The step is ready the
	// first time its output matches; `wait`, `wait-all`, and the implicit gate before the next
	// foreground step block until then. Without it, a background step is ready once started.
	Ready *StepReady `yaml:"ready,omitempty" json:"ready,omitempty" mapstructure:"ready"`
	// For lists the background step name(s) a `wait`/`cancel` action step targets.
	// Accepts a scalar or a sequence in YAML.
	For []string `yaml:"-" json:"for,omitempty" mapstructure:"for"`

	// DryRun is set by executors and is not read from user configuration.
	DryRun bool `yaml:"-" json:"-" mapstructure:"-"`
}

// UnmarshalYAML handles the keys whose meaning depends on shape or a sibling field:
//   - `output`     : scalar mode string or a structured ParallelOutputConfig.
//   - `prompt`     : scalar prompt string or structured SimulatePrompt for type: simulate.
//   - `with`       : the container action's parameters, decoded into Build/Run/Push/Inspect by `action`.
//   - `background` : boolean async marker, or a string style color.
//   - `for`        : scalar or sequence of target step names (wait/cancel).
//
//nolint:dupl // Task and WorkflowStep need distinct receivers while decoding the same YAML shape.
func (step *WorkflowStep) UnmarshalYAML(value *yaml.Node) error {
	type plain WorkflowStep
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
	*step = WorkflowStep(fresh)
	step.CursorSet = mappingHasField(value, "cursor")
	return applyStepPolymorphicNodes(nodes, step.Type, step.Action, &stepPolyTargets{
		output:    &step.Output,
		prompt:    &step.Prompt,
		simPrompt: &step.SimulatePrompt,
		cast:      &step.CastOutput,
		parallel:  &step.ParallelOutput,
		async:     &step.BackgroundAsync,
		color:     &step.Background,
		forList:   &step.For,
		steps:     &step.Steps,
		query:     &step.Query,
		search:    &step.SearchQuery,
		generic:   &step.With,
		container: containerActionTargets{Build: &step.Build, Run: &step.Run, Push: &step.Push, Inspect: &step.Inspect},
	})
}

// stepPolyNodes holds the extracted YAML nodes for a step's shape-dependent keys.
type stepPolyNodes struct {
	output     *yaml.Node
	prompt     *yaml.Node
	with       *yaml.Node
	background *yaml.Node
	forNode    *yaml.Node
	steps      *yaml.Node
	query      *yaml.Node
}

// stepPolyTargets bundles the destinations a step exposes for its polymorphic keys.
// It lets WorkflowStep and Task share one decode path (see applyStepPolymorphicNodes).
type stepPolyTargets struct {
	output    *string
	prompt    *string
	simPrompt **SimulatePrompt
	cast      **CastOutput
	parallel  **ParallelOutputConfig
	async     *bool
	color     *string
	forList   *[]string
	steps     *[]WorkflowStep
	query     *map[string]string
	search    *string
	generic   *map[string]any
	container containerActionTargets
}

// splitStepPolymorphicNodes peels the polymorphic keys (output/with/background/for)
// off the mapping so the remainder decodes via the plain struct path.
func splitStepPolymorphicNodes(value *yaml.Node) (stepPolyNodes, *yaml.Node) {
	outputNode, sanitized := splitMappingField(value, "output")
	promptNode, sanitized := splitMappingField(sanitized, "prompt")
	withNode, sanitized := splitMappingField(sanitized, "with")
	backgroundNode, sanitized := splitMappingField(sanitized, "background")
	forNode, sanitized := splitMappingField(sanitized, "for")
	stepsNode, sanitized := splitMappingField(sanitized, "steps")
	queryNode, sanitized := splitMappingField(sanitized, taskMapKeyQuery)
	return stepPolyNodes{output: outputNode, prompt: promptNode, with: withNode, background: backgroundNode, forNode: forNode, steps: stepsNode, query: queryNode}, sanitized
}

// applyStepPolymorphicNodes decodes the extracted nodes into the step's targets.
// The action is read from the already-decoded plain struct to select the container shape.
func applyStepPolymorphicNodes(nodes stepPolyNodes, stepType, action string, t *stepPolyTargets) error {
	if err := decodeWorkflowStepOutput(nodes.output, stepType, t.output, t.cast, t.parallel); err != nil {
		return err
	}
	if err := decodeStepPrompt(nodes.prompt, stepType, t.prompt, t.simPrompt); err != nil {
		return err
	}
	if err := decodeStepBackground(nodes.background, t.async, t.color); err != nil {
		return err
	}
	if err := decodeStringOrSlice(nodes.forNode, t.forList); err != nil {
		return err
	}
	if err := decodeWorkflowStepList(nodes.steps, t.steps); err != nil {
		return err
	}
	if err := decodeStepQuery(nodes.query, stepType, t.query, t.search); err != nil {
		return err
	}
	return decodeStepWith(nodes.with, stepType, action, t)
}

func decodeStepWith(node *yaml.Node, stepType, action string, t *stepPolyTargets) error {
	if node == nil {
		return nil
	}
	if strings.TrimSpace(stepType) == containerStepType {
		return decodeContainerWith(node, action, t.container)
	}
	if t.generic == nil {
		return nil
	}
	out := make(map[string]any)
	if err := node.Decode(&out); err != nil {
		return err
	}
	*t.generic = out
	return nil
}

func decodeWorkflowStepList(node *yaml.Node, out *[]WorkflowStep) error {
	if node == nil {
		return nil
	}
	if node.Kind != yaml.SequenceNode {
		return node.Decode(out)
	}
	steps := make([]WorkflowStep, 0, len(node.Content))
	for _, childNode := range node.Content {
		var step WorkflowStep
		if err := step.UnmarshalYAML(childNode); err != nil {
			return err
		}
		steps = append(steps, step)
	}
	*out = steps
	return nil
}

func decodeStepPrompt(node *yaml.Node, stepType string, prompt *string, simulate **SimulatePrompt) error {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	switch node.Kind {
	case yaml.ScalarNode:
		*prompt = node.Value
		return nil
	case yaml.MappingNode:
		if stepType != TaskTypeSimulate {
			return fmt.Errorf("%w: structured `prompt` is supported only for type %q", ErrWorkflowControlStepInvalid, TaskTypeSimulate)
		}
		var cfg SimulatePrompt
		if err := node.Decode(&cfg); err != nil {
			return err
		}
		*simulate = &cfg
		return nil
	default:
		return node.Decode(prompt)
	}
}

// decodeStepBackground routes the polymorphic `background:` key: a boolean value
// is the async-execution marker; any other scalar is a style background color.
func decodeStepBackground(node *yaml.Node, async *bool, color *string) error {
	if node == nil {
		return nil
	}
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("%w: `background` must be a boolean (async) or a color string", ErrWorkflowControlStepInvalid)
	}
	if node.Tag == "!!bool" {
		return node.Decode(async)
	}
	*color = node.Value
	return nil
}

// decodeStringOrSlice decodes a YAML scalar into a single-element slice or a
// sequence into a slice, so keys like `for:` accept `for: x` and `for: [x, y]`.
func decodeStringOrSlice(node *yaml.Node, out *[]string) error {
	// An alias decodes like the value its anchor names.
	node = resolveYAMLAlias(node)
	if node == nil {
		return nil
	}
	if node.Kind == yaml.ScalarNode {
		// Only genuine strings name a step; reject coerced scalars like
		// `for: true` (!!bool) or `for: 1` (!!int). Unquoted identifiers
		// (e.g. `for: cache`) resolve to !!str and still pass.
		if node.Tag != "!!str" {
			return fmt.Errorf("%w: `for` must be a string or list of strings, got %s", ErrWorkflowControlStepInvalid, node.Tag)
		}
		*out = []string{node.Value}
		return nil
	}
	return node.Decode(out)
}

// containerActionTargets bundles the four container action-struct pointers a step
// owns, so decodeContainerWith can populate the one selected by `action`.
type containerActionTargets struct {
	Build   **ContainerBuildStep
	Run     **ContainerRunStep
	Push    **ContainerPushStep
	Inspect **ContainerInspectStep
}

// decodeContainerWith decodes the `with:` params block into the container action
// struct selected by `action` (defaulting to `run`). It is shared by WorkflowStep
// and Task so both step flavors accept the same GitHub-style `action:`/`with:` shape.
func decodeContainerWith(node *yaml.Node, action string, t containerActionTargets) error {
	if node == nil {
		return nil
	}
	switch normalizeContainerAction(action) {
	case "build":
		return decodeYAMLInto(node, t.Build)
	case "push":
		return decodeYAMLInto(node, t.Push)
	case "inspect":
		return decodeYAMLInto(node, t.Inspect)
	case "run":
		return decodeYAMLInto(node, t.Run)
	default:
		return fmt.Errorf("%w: container `action: %s` does not accept a `with:` block", ErrWorkflowControlStepInvalid, action)
	}
}

// decodeYAMLInto decodes a YAML node into a freshly allocated T and stores it
// in dst, rejecting any field not defined on T (e.g. an unsupported `secrets:` on
// a `with:` block that only supports `context`/`tags`/etc.) rather than
// silently dropping it. See decodeYAMLKnownFields for why plain node.Decode
// can't do this.
func decodeYAMLInto[T any](node *yaml.Node, dst **T) error {
	var cfg T
	if err := decodeYAMLKnownFields(node, &cfg); err != nil {
		return fmt.Errorf("%w: %w", ErrWorkflowControlStepInvalid, err)
	}
	*dst = &cfg
	return nil
}

// decodeYAMLKnownFields decodes node into dst, rejecting fields not defined on
// dst's type (including nested structs). Only the stream-level yaml.Decoder
// supports a strict/KnownFields mode -- plain node.Decode has no such option
// -- so this re-marshals node and decodes it through a yaml.Decoder with
// KnownFields(true) instead.
func decodeYAMLKnownFields(node *yaml.Node, dst any) error {
	nodeBytes, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(nodeBytes))
	dec.KnownFields(true)
	return dec.Decode(dst)
}

// normalizeContainerAction returns the canonical container verb, defaulting an
// empty action to `run` (matching the runtime default in pkg/runner/step).
func normalizeContainerAction(action string) string {
	action = strings.TrimSpace(action)
	if action == "" {
		return "run"
	}
	return action
}

func decodeWorkflowStepOutput(node *yaml.Node, stepType string, scalar *string, cast **CastOutput, structured **ParallelOutputConfig) error {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	switch node.Kind {
	case yaml.ScalarNode:
		*scalar = node.Value
	case yaml.MappingNode:
		if stepType == TaskTypeCast {
			var cfg CastOutput
			if err := node.Decode(&cfg); err != nil {
				return err
			}
			*scalar = cfg.Mode
			*cast = &cfg
			return nil
		}
		var cfg ParallelOutputConfig
		if err := node.Decode(&cfg); err != nil {
			return err
		}
		*scalar = cfg.Mode
		*structured = &cfg
	default:
		return node.Decode(scalar)
	}
	return nil
}

func splitMappingField(value *yaml.Node, field string) (*yaml.Node, *yaml.Node) {
	if value == nil || value.Kind != yaml.MappingNode {
		return nil, value
	}
	copied := *value
	copied.Content = make([]*yaml.Node, 0, len(value.Content))
	var fieldNode *yaml.Node
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := value.Content[i]
		val := value.Content[i+1]
		if key.Value == field {
			fieldNode = val
			continue
		}
		copied.Content = append(copied.Content, key, val)
	}
	return fieldNode, &copied
}

//nolint:unparam // field parameter kept generic; currently only "cursor" is checked but the helper is shared across task.go and workflow.go for future field checks.
func mappingHasField(value *yaml.Node, field string) bool {
	if value == nil || value.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		if value.Content[i].Value == field {
			return true
		}
	}
	return false
}

func mapHasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

// Expect defines the success criteria of a step or Atmos Automation Language call. `expect`
// says what success looks like, and `retry` says what happens when an attempt does not succeed.
//
// An http step uses Status and Response; when both are unset, any 2xx response succeeds. A shell
// step and exec.run use Stdout, Stderr, and Output, which apply after the command exits with code
// 0. Every pattern list that is set must have at least one matching pattern. Patterns may be
// written as /.../ literals (surrounding slashes are stripped) or bare regex strings. Command
// output patterns match in multiline mode, so ^ and $ anchor at line boundaries.
type Expect struct {
	// Status lists acceptable HTTP status codes. When set, the response status must be in this list.
	Status []int `yaml:"status,omitempty" json:"status,omitempty" mapstructure:"status"`
	// Response lists regular expressions; when set, the response body must match at least one.
	Response []string `yaml:"response,omitempty" json:"response,omitempty" mapstructure:"response"`
	// Stdout lists regular expressions; when set, the command's stdout must match at least one.
	Stdout []string `yaml:"stdout,omitempty" json:"stdout,omitempty" mapstructure:"stdout"`
	// Stderr lists regular expressions; when set, the command's stderr must match at least one.
	Stderr []string `yaml:"stderr,omitempty" json:"stderr,omitempty" mapstructure:"stderr"`
	// Output lists regular expressions; when set, the command's stdout and stderr together must
	// match at least one. Stdout comes first, then stderr.
	Output []string `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`
}

// HasCommandCriteria reports whether expect declares any command-output criteria.
func (e *Expect) HasCommandCriteria() bool {
	return e != nil && (len(e.Stdout) > 0 || len(e.Stderr) > 0 || len(e.Output) > 0)
}

// HasHTTPCriteria reports whether expect declares any HTTP response criteria.
func (e *Expect) HasHTTPCriteria() bool {
	return e != nil && (len(e.Status) > 0 || len(e.Response) > 0)
}

// CastOutput defines output artifact paths for a cast workflow step.
type CastOutput struct {
	Mode  string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode"`
	Cast  string `yaml:"cast,omitempty" json:"cast,omitempty" mapstructure:"cast"`
	GIF   string `yaml:"gif,omitempty" json:"gif,omitempty" mapstructure:"gif"`
	MP4   string `yaml:"mp4,omitempty" json:"mp4,omitempty" mapstructure:"mp4"`
	HTML  string `yaml:"html,omitempty" json:"html,omitempty" mapstructure:"html"`
	ASCII string `yaml:"ascii,omitempty" json:"ascii,omitempty" mapstructure:"ascii"`
	PNG   string `yaml:"png,omitempty" json:"png,omitempty" mapstructure:"png"`
	JPG   string `yaml:"jpg,omitempty" json:"jpg,omitempty" mapstructure:"jpg"`
	// TapeOutputFormats records which artifact formats were seeded by tape Output directives.
	// Only those formats may replace existing files; explicit output fields stay protected.
	TapeOutputFormats map[string]bool `yaml:"-" json:"-" mapstructure:"-"`
	// Intermediate is set internally (never from YAML) when Cast is a temporary file the caller
	// renders and deletes (atmos cast record --output=<gif|mp4|...>), so its path is not announced.
	Intermediate bool `yaml:"-" json:"-" mapstructure:"-"`
}

// WorkflowDefinition represents a complete workflow with steps.
type WorkflowDefinition struct {
	Description      string `yaml:"description,omitempty" json:"description,omitempty" mapstructure:"description"`
	WorkingDirectory string `yaml:"working_directory,omitempty" json:"working_directory,omitempty" mapstructure:"working_directory"`
	// Dependencies lists external tools required for this workflow to execute successfully.
	Dependencies *Dependencies      `yaml:"dependencies,omitempty" json:"dependencies,omitempty" mapstructure:"dependencies"`
	Steps        []WorkflowStep     `yaml:"steps" json:"steps" mapstructure:"steps"`
	Stack        string             `yaml:"stack,omitempty" json:"stack,omitempty" mapstructure:"stack"`
	Env          map[string]string  `yaml:"env,omitempty" json:"env,omitempty" mapstructure:"env"`
	Container    *WorkflowContainer `yaml:"container,omitempty" json:"container,omitempty" mapstructure:"container"`

	// Output mode fields.
	Output   string          `yaml:"output,omitempty" json:"output,omitempty" mapstructure:"output"`       // Default output mode for steps.
	Viewport *ViewportConfig `yaml:"viewport,omitempty" json:"viewport,omitempty" mapstructure:"viewport"` // Default viewport settings.
	Show     *ShowConfig     `yaml:"show,omitempty" json:"show,omitempty" mapstructure:"show"`             // Default show settings for steps.
}

type WorkflowConfig map[string]WorkflowDefinition

type WorkflowManifest struct {
	Name        string         `yaml:"name,omitempty" json:"name,omitempty" mapstructure:"name"`
	Description string         `yaml:"description,omitempty" json:"description,omitempty" mapstructure:"description"`
	Workflows   WorkflowConfig `yaml:"workflows" json:"workflows" mapstructure:"workflows"`
}
