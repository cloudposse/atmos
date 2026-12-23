package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"
	"github.com/google/uuid"
	"github.com/samber/lo"
	"mvdan.cc/sh/v3/shell"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/tui/templates/term"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	w "github.com/cloudposse/atmos/internal/tui/workflow"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	"github.com/cloudposse/atmos/pkg/background"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/dependencies"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/expect"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/ui"
	u "github.com/cloudposse/atmos/pkg/utils"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
)

// Workflow error title for formatted output.
const WorkflowErrTitle = "Workflow Error"

// workflowTemplatePasses is the number of template render passes the workflow
// step executor uses, matching the custom command step path (cmd_utils.go) so
// multi-level templates resolve identically in both.
const workflowTemplatePasses = 3

// bgRunIDLen is the length of the short per-run id used to scope background container
// instance names when no explicit `--stack` is given.
const bgRunIDLen = 8

// logKeyStep is the structured-log field key used for a workflow step's identity.
const logKeyStep = "step"

// Local errors not in shared package (workflow-specific internal errors).
var (
	ErrNoWorkflowFilesToSelect = errors.New("no workflow files to select from")
	ErrNonTTYWorkflowSelection = errors.New("interactive workflow selection not available in non-TTY or CI environments")
)

// KnownWorkflowErrors contains all known workflow sentinel errors for error handling.
var KnownWorkflowErrors = []error{
	errUtils.ErrWorkflowNoSteps,
	errUtils.ErrInvalidWorkflowStepType,
	errUtils.ErrInvalidFromStep,
	errUtils.ErrWorkflowStepFailed,
	errUtils.ErrWorkflowNoWorkflow,
	errUtils.ErrWorkflowFileNotFound,
	errUtils.ErrInvalidWorkflowManifest,
}

// workflowStepErrorContext contains context needed to build workflow step errors.
type workflowStepErrorContext struct {
	WorkflowPath     string
	WorkflowBasePath string
	Workflow         string
	StepName         string
	Command          string
	CommandType      string
	FinalStack       string
	// Interpreter is the interpreter of a `type: script` step, which has no command string.
	Interpreter string
}

// buildWorkflowStepError builds an error with resume hints when a workflow step fails.
func buildWorkflowStepError(err error, ctx *workflowStepErrorContext) error {
	log.Debug("Workflow failed", "error", err)

	// Remove the workflow base path, stacks/workflows.
	workflowFileName := strings.TrimPrefix(filepath.ToSlash(ctx.WorkflowPath), filepath.ToSlash(ctx.WorkflowBasePath))
	// Remove the leading slash.
	workflowFileName = strings.TrimPrefix(workflowFileName, "/")
	// Remove the file extension.
	workflowFileName = strings.TrimSuffix(workflowFileName, filepath.Ext(workflowFileName))

	resumeCommand := fmt.Sprintf(
		"%s workflow %s -f %s --from-step '%s'",
		config.AtmosCommand,
		ctx.Workflow,
		workflowFileName,
		ctx.StepName,
	)

	// Add stack parameter to resume command if a stack was used.
	if ctx.FinalStack != "" {
		resumeCommand = fmt.Sprintf("%s -s '%s'", resumeCommand, ctx.FinalStack)
	}

	failedCmd := ctx.Command
	if ctx.CommandType == config.AtmosCommand {
		failedCmd = config.AtmosCommand + " " + ctx.Command
		// Add stack parameter to failed command if a stack was used.
		if ctx.FinalStack != "" {
			failedCmd = fmt.Sprintf("%s -s '%s'", failedCmd, ctx.FinalStack)
		}
	}

	// Build error with context about the failed command.
	// Use WithCause (not a manual fmt.Errorf("%w: %w", ...) dual-wrap) so hints
	// and safe-details attached deep inside err (e.g. by a step handler's own
	// errUtils.Build(...).WithHint(...).WithContext(...)) survive rendering.
	// cockroachdb/errors' hint/safe-detail extraction walks the chain via
	// UnwrapOnce and treats a Go 1.20 multi-error (the Unwrap() []error a dual
	// %w produces) as an opaque leaf node, so wrapping first and calling
	// errUtils.Build after would silently drop everything below that node.
	// WithCause extracts hints/context from err eagerly, before any wrapping,
	// so they end up on this builder regardless. errors.Is() against both
	// ErrWorkflowStepFailed and the original err still holds (WithCause's
	// contract), and the underlying error's exit code is still read from err
	// directly below.
	//
	// Commands are wrapped in code fences for proper formatting and copy-paste.
	// Single quotes are used for shell safety (step names and stacks can contain spaces).
	builder := errUtils.Build(errUtils.ErrWorkflowStepFailed).
		WithCause(err).
		WithTitle("Workflow Error").
		WithHintf("To resume the workflow from this step, run:\n\n```shell\n%s\n```", resumeCommand)

	builder = withFailedStepExplanation(builder, failedCmd, ctx)

	// Extract exit code from the underlying error if available.
	if exitCode := errUtils.GetExitCode(err); exitCode != 0 {
		builder = builder.WithExitCode(exitCode)
	}

	return builder.Err()
}

// withFailedStepExplanation says which step failed. Script steps carry no command string, so they
// are described by name and interpreter; any other step with no command gets no explanation rather
// than an empty code block.
func withFailedStepExplanation(builder *errUtils.ErrorBuilder, failedCmd string, ctx *workflowStepErrorContext) *errUtils.ErrorBuilder {
	switch {
	case failedCmd != "":
		return builder.WithExplanationf("The following command failed to execute:\n\n```shell\n%s\n```", failedCmd)
	case ctx.CommandType == schema.TaskTypeScript && strings.TrimSpace(ctx.Interpreter) != "":
		return builder.WithExplanationf("The script step `%s` (interpreter: `%s`) failed to execute.", ctx.StepName, strings.TrimSpace(ctx.Interpreter))
	case ctx.CommandType == schema.TaskTypeScript:
		return builder.WithExplanationf("The script step `%s` failed to execute.", ctx.StepName)
	default:
		return builder
	}
}

// prepareStepEnvironment prepares environment variables for a workflow step.
// baseEnv should already contain system env + global env + toolchain PATH.
// This function merges workflow env, persistent env-step values, and step env on
// top, then handles auth if needed.
// Returns the environment variables to use for the step.
func prepareStepEnvironment(
	ctx context.Context,
	baseEnv []string,
	stepIdentity string,
	stepName string,
	authManager auth.AuthManager,
	workflowEnvMap map[string]string,
	persistentEnvMap map[string]string,
	stepEnvMap map[string]string,
	deliversEnvironment bool,
) ([]string, error) {
	// Make a copy of baseEnv to avoid modifying the caller's slice.
	stepEnv := make([]string, len(baseEnv))
	copy(stepEnv, baseEnv)

	// Merge workflow, persistent env-step, and step env vars into a single map.
	// Later layers take precedence, so a current step's env can override a value
	// established by an earlier env step.
	// This ensures duplicate keys are resolved before adding to the environment.
	mergedEnv := make(map[string]string, len(workflowEnvMap))
	for k, v := range workflowEnvMap {
		mergedEnv[k] = v
	}
	for k, v := range persistentEnvMap {
		mergedEnv[k] = v
	}
	for k, v := range stepEnvMap {
		mergedEnv[k] = v
	}
	if pathOverride, ok := mergedEnv["PATH"]; ok {
		// Workflow templates commonly extend PATH with the process PATH, for example
		// `PATH: /workspace/.context/bin:{{ env "PATH" }}`. At this point baseEnv
		// has already added the workflow toolchain directories, so replacing PATH
		// would otherwise make declared tools unavailable to the step.
		mergedEnv["PATH"] = mergeWorkflowPath(pathOverride, lastEnvironmentValue(baseEnv, "PATH"))
	}
	if len(mergedEnv) > 0 {
		stepEnv = append(stepEnv, envpkg.ConvertMapToSlice(mergedEnv)...)
	}

	// No identity specified, use base environment (system + global + toolchain + workflow + persistent + step env).
	if stepIdentity == "" {
		if deliversEnvironment {
			return stepEnv, guard.UnmanagedEnvironment(ctx)
		}
		return stepEnv, nil
	}

	if authManager == nil {
		return nil, errUtils.Build(errUtils.ErrAuthManager).
			WithExplanation("auth manager is not initialized").
			WithContext("identity", stepIdentity).
			WithContext(logKeyStep, stepName).
			Err()
	}

	// Try to use cached credentials first (passive check, no prompts).
	// Only authenticate if cached credentials are not available or expired.
	if _, err := authManager.GetCachedCredentials(ctx, stepIdentity); err != nil {
		if guard.IsCredentialPolicyFailure(err) {
			return nil, err
		}
		log.Debug("No valid cached credentials found, authenticating", "identity", stepIdentity, "error", err)
		// No valid cached credentials - perform full authentication.
		if _, err = authManager.Authenticate(ctx, stepIdentity); err != nil {
			// Check for user cancellation - return clean error without wrapping.
			if errors.Is(err, errUtils.ErrUserAborted) {
				return nil, errUtils.ErrUserAborted
			}
			// Scope with the identity first so it is never lost (the manager's own scope is deduplicated).
			return nil, errUtils.WrapAuthenticationFailed(errUtils.WrapAuthenticationFailed(err, "identity %q", stepIdentity), "step %q", stepName)
		}
	}

	// Prepare shell environment with authentication credentials.
	// Pass stepEnv (system + global + toolchain + workflow + step) to let auth configure credentials.
	authEnv, authErr := authManager.PrepareShellEnvironment(ctx, stepIdentity, stepEnv)
	if authErr != nil {
		return nil, fmt.Errorf("%w: failed to prepare shell environment for identity %q in step %q: %w", errUtils.ErrAuthenticationFailed, stepIdentity, stepName, authErr)
	}
	stepEnv = authEnv

	log.Debug("Prepared environment with identity", "identity", stepIdentity, logKeyStep, stepName)
	return stepEnv, nil
}

// lastEnvironmentValue returns the effective value for key in env, where later
// entries take precedence. This matches the environment semantics used for
// subprocesses and lets a toolchain PATH override the inherited system PATH.
func lastEnvironmentValue(env []string, key string) string {
	var value string
	for _, entry := range env {
		entryKey, entryValue, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(entryKey, key) {
			value = entryValue
		}
	}
	return value
}

// mergeWorkflowPath combines a workflow PATH override with the already
// toolchain-augmented PATH. When both values share a suffix, that suffix is
// retained once and toolchain directories are placed after the custom prefix.
func mergeWorkflowPath(overridePath string, toolchainPath string) string {
	if overridePath == "" || toolchainPath == "" {
		return overridePath
	}

	separator := string(os.PathListSeparator)
	overrideEntries := strings.Split(overridePath, separator)
	toolchainEntries := strings.Split(toolchainPath, separator)

	commonSuffix := 0
	for commonSuffix < len(overrideEntries) && commonSuffix < len(toolchainEntries) {
		overrideEntry := overrideEntries[len(overrideEntries)-1-commonSuffix]
		toolchainEntry := toolchainEntries[len(toolchainEntries)-1-commonSuffix]
		if overrideEntry != toolchainEntry {
			break
		}
		commonSuffix++
	}

	merged := make([]string, 0, len(overrideEntries))
	merged = append(merged, overrideEntries[:len(overrideEntries)-commonSuffix]...)
	merged = append(merged, toolchainEntries[:len(toolchainEntries)-commonSuffix]...)
	merged = append(merged, overrideEntries[len(overrideEntries)-commonSuffix:]...)
	return strings.Join(merged, separator)
}

// IsKnownWorkflowError returns true if the error matches any known workflow error.
// This includes ExitCodeError which indicates a subcommand failure that's already been reported.
func IsKnownWorkflowError(err error) bool {
	// Check if it's an ExitCodeError - these are already reported by the subcommand
	var exitCodeErr errUtils.ExitCodeError
	if errors.As(err, &exitCodeErr) {
		return true
	}

	// Check known workflow errors
	for _, knownErr := range KnownWorkflowErrors {
		if errors.Is(err, knownErr) {
			return true
		}
	}
	return false
}

// checkAndMergeDefaultIdentity checks if there's a default identity configured in atmos.yaml or stack configs.
// If a default identity is found in stack configs, it merges it into atmosConfig.Auth.
// Stack defaults take precedence over atmos.yaml defaults (following Atmos inheritance model).
// Returns true if a default identity exists after merging.
func checkAndMergeDefaultIdentity(atmosConfig *schema.AtmosConfiguration) bool {
	if len(atmosConfig.Auth.Identities) == 0 {
		return false
	}

	// Always load stack configs - stack defaults take precedence over atmos.yaml.
	stackDefaults, err := config.LoadStackAuthDefaults(atmosConfig)
	if err != nil {
		// On error, fall back to checking atmos.yaml defaults.
		for _, identity := range atmosConfig.Auth.Identities {
			if identity.Default {
				return true
			}
		}
		return false
	}

	// Merge stack defaults into auth config (stack takes precedence).
	if len(stackDefaults) > 0 {
		config.MergeStackAuthDefaults(&atmosConfig.Auth, stackDefaults)
	}

	// Check if we have a default after merging.
	for _, identity := range atmosConfig.Auth.Identities {
		if identity.Default {
			return true
		}
	}

	return false
}

// workflowCommandFilters carries optional, out-of-band ExecuteWorkflow invocation parameters
// that don't warrant their own required arguments: tags/labels filtering, and (see
// dependenciesResolved) whether this invocation is itself a dependency dispatch.
type workflowCommandFilters struct {
	tags   []string
	labels string
	// dependenciesResolved marks this ExecuteWorkflow call as already running inside another
	// workflow's dependency graph (see WorkflowRunner), so ExecuteWorkflow must skip resolving
	// and running its OWN dependencies.workflows/dependencies.commands again. Without this, a
	// workflow depended on by another workflow would have its dependency graph built and
	// executed twice: once by the parent's taskgraph.Run (which already discovers and runs the
	// full transitive closure through WorkflowLookup), and again here, redundantly -- and a
	// cycle reachable only through this workflow's own dependencies would be checked against a
	// second, independent graph the parent's cycle detection never sees, rather than being
	// caught once, up front, as part of the parent's single full-closure graph build.
	dependenciesResolved bool
}

// ExecuteWorkflow executes an Atmos workflow.
func ExecuteWorkflow(
	atmosConfig schema.AtmosConfiguration,
	workflow string,
	workflowPath string,
	workflowDefinition *schema.WorkflowDefinition,
	dryRun bool,
	commandLineStack string,
	fromStep string,
	commandLineIdentity string,
	commandLineFilters ...workflowCommandFilters,
) (retErr error) {
	defer perf.Track(&atmosConfig, "exec.ExecuteWorkflow")()
	commandFilters := workflowCommandFilters{}
	if len(commandLineFilters) > 0 {
		commandFilters = commandLineFilters[0]
	}
	var activeContainer *workflowPkg.ContainerSession
	defer func() {
		if activeContainer == nil {
			return
		}
		if cleanupErr := activeContainer.Cleanup(retErr == nil); cleanupErr != nil && retErr == nil {
			retErr = cleanupErr
		}
	}()

	// Reset step executor state at the start of each workflow to ensure clean variable scope.
	ResetStepExecutorState()

	// Initialize step executor with stage count for stage step type.
	initStepExecutorWithStages(workflowDefinition)

	// Resolve inline workflow step commands and env through the same template
	// engine custom command steps use (full Atmos renderer + multi-pass), so
	// {{ .steps.* }} / {{ .env.* }} / {{ .flags.* }} and template functions
	// behave identically in both. Flags are protected so a flag value containing
	// template markers is not re-evaluated on later passes (mirrors cmd_utils).
	workflowVars := stepExecutorState.Variables()
	// Artifact steps record into one CI report that is written after the workflow ends, even on failure.
	defer workflowVars.UseArtifactReport(&atmosConfig)()
	// Step templates honor templates.settings.delimiters for projects on the
	// templates.step_delimiters edition behavior; earlier pins keep "{{ }}".
	if err := workflowVars.ApplyTemplateDelimiters(&atmosConfig); err != nil {
		return err
	}
	stepDelims := workflowVars.TemplateDelimiters()
	workflowVars.SetTemplateRenderer(func(name, input string, data any) (string, error) {
		return ProcessStepTmpl(&atmosConfig, name, input, data, stepDelims)
	})
	workflowVars.SetTemplatePasses(workflowTemplatePasses)
	workflowVars.ProtectTemplateRoots("Flags", "flags")

	// Evaluate value-producing YAML functions (!env, !exec) in interactive step
	// fields (default/prompt/placeholder/options). Workflow manifests are parsed
	// with UnmarshalYAML, which leaves these as literal "!env ..." strings; this
	// lets interactive steps source defaults from the environment in CI.
	if err := resolveWorkflowStepFunctions(&atmosConfig, workflowDefinition); err != nil {
		return err
	}

	steps := workflowDefinition.Steps

	if len(steps) == 0 {
		return errUtils.Build(errUtils.ErrWorkflowNoSteps).
			WithTitle(WorkflowErrTitle).
			WithExplanationf("Workflow `%s` is empty and requires at least one step to execute.", workflow).
			WithContext("workflow", workflow).
			WithExitCode(1).
			Err()
	}

	// Check if the workflow steps have the `name` attribute
	checkAndGenerateWorkflowStepNames(workflowDefinition)

	// Background container services started by `background: true` steps are tracked in
	// a run-scoped registry. runCtx propagates cancellation (Ctrl-C / step failure) to
	// readiness waits and teardown. Any service still running when the workflow ends —
	// or when it exits early on error — is auto-torn-down here (implicit, since a service
	// never exits on its own); an explicit `cancel` step removes it from the registry first.
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	bgRegistry := background.NewRegistry()
	// bgGated records background steps that have already passed their readiness gate,
	// so the implicit gate before each foreground step does not re-probe them.
	bgGated := map[string]bool{}
	// Scope background container instance names per run. An explicit `--stack` is honored
	// verbatim (override path); otherwise use a run-specific id rather than the shared
	// workflow/stack name, so concurrent executions of the same workflow do not collide
	// on the same container.
	bgStack := commandLineStack
	if bgStack == "" {
		bgStack = "run-" + uuid.NewString()[:bgRunIDLen]
	}
	// Background steps are started by the runner registered for their type: container services by
	// the container runtime, shell steps by the process supervisor in pkg/background.
	bgRunner := background.NewDispatcher(map[string]background.Runner{
		"container":          &workflowPkg.ContainerRunner{Stack: bgStack, DryRun: dryRun},
		schema.TaskTypeShell: &workflowPkg.ShellRunner{DryRun: dryRun},
	})
	defer func() {
		if stopErr := bgRegistry.StopAll(runCtx); stopErr != nil {
			retErr = errors.Join(retErr, stopErr)
		}
	}()

	// Validate exec steps before executing anything: an exec step replaces
	// the Atmos process, so it must be the final step and must not set
	// supervisor-only fields (tty, interactive, retry, timeout, output).
	validationErr := schema.ValidateWorkflowSteps(workflowDefinition.Steps)
	if validationErr == nil {
		// The workflow-level `output` is the default mode of every step, so it must name a real mode.
		validationErr = schema.ValidateRenderedOutputMode(fmt.Sprintf("workflow %q", workflow), workflowDefinition.Output)
	}
	if err := validationErr; err != nil {
		return errUtils.Build(err).
			WithTitle(WorkflowErrTitle).
			WithHint("Check workflow step type, nested steps, needs dependencies, and control-step output/fail configuration").
			WithContext("workflow", workflow).
			WithExitCode(1).
			Err()
	}

	// Reject embedded interpreters (Starlark) under an enabled container up front, so the
	// failure is reported before any earlier step has already run.
	if err := workflowPkg.ValidateEmbeddedInterpreters(fmt.Sprintf("Workflow `%s`", workflow), workflowDefinition, workflowPkg.WithEmbeddedDelimiters(stepDelims)); err != nil {
		return err
	}

	log.Debug("Executing workflow", "workflow", workflow, "path", workflowPath)

	if atmosConfig.Logs.Level == u.LogLevelTrace || atmosConfig.Logs.Level == u.LogLevelDebug {
		err := u.PrintAsYAMLToFileDescriptor(&atmosConfig, workflowDefinition)
		if err != nil {
			return err
		}
	}

	// If `--from-step` is specified, skip all the previous steps
	if fromStep != "" {
		steps = lo.DropWhile[schema.WorkflowStep](steps, func(step schema.WorkflowStep) bool {
			return step.Name != fromStep
		})

		if len(steps) == 0 {
			stepNames := lo.Map(workflowDefinition.Steps, func(step schema.WorkflowStep, _ int) string { return step.Name })
			return errUtils.Build(errUtils.ErrInvalidFromStep).
				WithTitle(WorkflowErrTitle).
				WithExplanationf("The `--from-step` flag was set to `%s`, but this step does not exist in workflow `%s`.\n\n### Available steps:\n\n%s", fromStep, workflow, u.FormatList(stepNames)).
				WithContext("from_step", fromStep).
				WithContext("workflow", workflow).
				WithExitCode(1).
				Err()
		}
	}

	// Ensure toolchain dependencies are installed and build PATH for workflow steps.
	tenv, err := dependencies.ForWorkflow(&atmosConfig, workflowDefinition)
	if err != nil {
		return err
	}

	// Create auth manager if any runnable step has an identity or if command-line identity is specified.
	// We check once upfront to avoid repeated initialization.
	var authManager auth.AuthManager
	var authStackInfo *schema.ConfigAndStacksInfo
	authNeed, err := workflowPkg.StepsNeedAuth(steps, workflowPkg.AuthPreflight{
		Workflow:            workflow,
		Definition:          workflowDefinition,
		CommandLineStack:    commandLineStack,
		CommandLineIdentity: commandLineIdentity,
		Env:                 workflowDefinition.Env,
	})
	if err != nil {
		return err
	}
	if authNeed != workflowPkg.AuthNotNeeded {
		// Create a ConfigAndStacksInfo for the auth manager to populate with AuthContext.
		// This enables YAML template functions to access authenticated credentials.
		authStackInfo = &schema.ConfigAndStacksInfo{
			AuthContext: &schema.AuthContext{},
		}

		credStore := credentials.NewCredentialStoreWithConfig(&atmosConfig.Auth)
		validator := validation.NewValidator()
		var err error
		authManager, err = auth.NewAuthManager(&atmosConfig.Auth, credStore, validator, authStackInfo, atmosConfig.CliConfigPath)
		switch {
		case err != nil && authNeed == workflowPkg.AuthNeeded:
			return fmt.Errorf("%w: %w", errUtils.ErrFailedToInitializeAuthManager, err)
		case err != nil:
			// Only failure handlers or nested children need an identity, so the run must not depend
			// on the auth configuration before they run: a handler or child with an identity fails
			// when it runs, and a best-effort group keeps that failure inside the group.
			log.Warn("Could not initialize the auth manager; a failure handler or nested step that uses an identity will fail", "workflow", workflow, "error", err)
			authManager = nil
		}
	}

	// Resolve and run dependencies.commands/dependencies.workflows before any of this
	// workflow's own steps, concurrently by default via pkg/taskgraph's DAG scheduler. Skipped
	// when this workflow is itself being invoked as someone else's dependency (see
	// workflowCommandFilters.dependenciesResolved) -- the caller's taskgraph run already
	// discovered and satisfied these as part of its own full-transitive-closure graph.
	if direct := taskgraph.RefsFromDependencies(workflowDefinition.Dependencies.OrEmpty()); len(direct) > 0 && !commandFilters.dependenciesResolved {
		if err := taskgraph.Run(
			context.Background(), direct,
			taskgraph.WithWorkflowRunner(WorkflowRunner(&atmosConfig, workflowPath, dryRun, commandLineIdentity)),
			taskgraph.WithWorkflowLookup(WorkflowLookup(&atmosConfig, workflowPath)),
			taskgraph.WithCommandRunner(commandRunnerViaSubprocess(&atmosConfig)),
			taskgraph.WithCommandLookup(CommandLookup(&atmosConfig)),
		); err != nil {
			return err
		}
	}

	// Construct base environment once: system env + global env + toolchain PATH.
	// This is reused for all steps, with workflow/step env vars merged on top per step.
	baseEnv := envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env)
	baseEnv = append(baseEnv, tenv.EnvVars()...)
	persistentEnv := make(map[string]string)

	// Freshness checker for steps' `inputs:` (sources/generates/check), shared across all
	// steps in this workflow run. State persists under a project-relative directory so it
	// composes with ci.cache.includes: for cross-CI-run persistence.
	freshnessChecker := freshness.NewChecker()
	freshnessStateDir := freshness.StateDir(atmosConfig.BasePath)
	freshnessScope := "workflow:" + workflowPath + ":" + workflow

	// Initialize show renderer for header/flags display.
	showRenderer := workflowPkg.NewShowRenderer()

	// Build flags map for header display.
	flags := buildWorkflowFlagsMap(commandLineStack, commandLineIdentity, dryRun, fromStep)

	// Initialize progress renderer if enabled.
	totalSteps := len(steps)
	progressRenderer := workflowPkg.NewProgressRenderer(workflowDefinition, totalSteps)

	// Render header before first step (if enabled).
	showRenderer.RenderHeaderIfNeeded(workflowDefinition, workflow, flags)

	var workflowErr error
	conditionStatus := schema.ConditionPredicateSuccess
	for stepIdx, step := range steps {
		// Resolved ahead of the when: check (rather than where it's used further below) since
		// the freshness checker needs it to resolve inputs.sources/artifacts.paths relative to
		// the step's own working directory, not process CWD.
		stepWorkDir := workflowPkg.CalculateWorkingDirectory(workflowDefinition, &step, atmosConfig.BasePath)
		if stepWorkDir == "" {
			stepWorkDir = "."
		}

		stepIdentity := strings.TrimSpace(step.Identity)
		// The workflow `stack` attribute overrides the stack in the `command` (if specified).
		// The step `stack` attribute overrides the stack in the `command` and the workflow `stack` attribute.
		// The stack defined on the command line has the highest priority.
		// Resolved ahead of the freshness check so the step's `artifacts.images` render with the stack the step runs with.
		finalStack := workflowPkg.ResolveStepStack(workflowDefinition, &step, commandLineStack)

		// If step doesn't specify identity, use command-line identity (if provided).
		if stepIdentity == "" && commandLineIdentity != "" {
			stepIdentity = commandLineIdentity
		}
		// The step's env values, freshness patterns, and command all render with its own stack, so set
		// it before anything renders; a stale stack from the previous step must never reach them.
		workflowVars.SetFlag("stack", finalStack)
		commandType := strings.TrimSpace(step.Type)
		if commandType == "" {
			commandType = "atmos"
		}
		containerStep := workflowPkg.StepContainerOverride(&step) ||
			workflowDefinition.Container.IsEnabled() && !workflowPkg.StepContainerDisabled(&step)
		envCtx := StepCredentialContext(context.Background(), &step, commandType, atmosConfig.Env, containerStep)
		environmentIdentity := stepIdentity
		if commandType == "publish" {
			environmentIdentity = "" // Publishing authenticates only after target and dry-run validation.
		}

		conditionContext := workflowPkg.BuildConditionContext(workflow, workflowDefinition, &step, commandLineStack, workflowDefinition.Env)
		conditionContext.Status = conditionStatus
		declared := freshness.StepDeclarations{Inputs: step.Inputs, Artifacts: step.Artifacts, Preconditions: step.Preconditions}
		// The declarations as written; the success record renders them with the environment the step runs with.
		writtenDeclared := declared
		effectiveWhen := freshness.EffectiveWhen(step.When, declared)
		// A condition that holds or fails regardless of freshness facts is evaluated first, so a step
		// it skips never renders its environment, and an env template error on a skipped step
		// neither fails the workflow nor flips the status later steps check.
		renderTiming := freshness.PlanRender(effectiveWhen, declared)
		freshnessEnv := workflowStepFreshnessEnv(envCtx, commandType, &step, authManager, &workflowPkg.WorkflowFreshnessEnv{
			WorkflowEnv: workflowDefinition.Env, PersistentEnv: persistentEnv, BaseEnv: baseEnv,
			Stack: finalStack, Identity: environmentIdentity,
		})
		// renderDeclared renders the step's freshness declarations into declared. It reports false
		// when the step failed on its environment (recorded as a step failure) and returns any
		// other render error, which is fatal to the workflow.
		renderDeclared := func() (bool, error) {
			rendered, stepErr, fatalErr := workflowPkg.RenderWorkflowStepFreshness(workflowVars, &step, freshnessEnv, declared)
			if fatalErr != nil {
				return false, fatalErr
			}
			if stepErr != nil {
				workflowErr = errors.Join(workflowErr, stepErr)
				conditionStatus = schema.ConditionPredicateFailure
				return false, nil
			}
			declared = rendered
			return true, nil
		}
		if renderTiming == freshness.RenderBeforeWhen {
			// A condition that is false whatever the freshness facts turn out to be skips the step
			// before rendering, so a skipped step never prepares its identity's environment; the auth
			// preflight (workflowPkg.StepsNeedAuth) makes the same call and may not create the manager.
			mayRun, mayErr := freshness.MayRunBeforeFacts(effectiveWhen, &conditionContext)
			if mayErr != nil {
				// The full evaluation below fails the same way once it is reached, so the step
				// renders first: a step that fails on its environment is recorded as a step failure,
				// as when no check runs before rendering, and the condition error is reported with it.
				log.Debug("Deferring a `when` condition error to full evaluation", logKeyStep, step.Name, "error", mayErr)
				mayRun = true
			}
			if !mayRun {
				log.Debug("Skipping workflow step, `when` condition can't match", logKeyStep, step.Name)
				continue
			}
			ok, renderErr := renderDeclared()
			if renderErr != nil {
				return errors.Join(workflowErr, mayErr, renderErr)
			}
			if !ok {
				// The step failed on its environment; a condition error found before rendering is
				// still reported, while later steps (failure handlers) run.
				workflowErr = errors.Join(workflowErr, mayErr)
				continue
			}
			id := freshness.StepIdentity{BaseDir: stepWorkDir, StateDir: freshnessStateDir, Scope: freshnessScope, StepName: step.Name}
			// A step that declares `artifacts.images` checks the registry with the environment the step runs with
			// (workflow env, persistent env-step exports, step env, identity), for the image references rendered with
			// the step's own template variables, including the stack flag it runs with and the environment it runs with as `.env`
			// (the copy in declared).
			stepEnvSource := &workflowPkg.WorkflowStepEnv{BaseEnv: baseEnv, WorkflowEnv: workflowDefinition.Env, PersistentEnv: persistentEnv, Step: &step, Resolve: workflowVars.ResolveWithFallback}
			facts, factsErr := workflowPkg.ComputeStepFacts(freshnessChecker, &declared, id, &workflowPkg.StepFreshnessOptions{AuthManager: authManager, StepName: step.Name, Identity: stepIdentity, Resolve: workflowVars.Resolve, ResolveWith: workflowVars.ResolveWith, Env: stepEnvSource, When: effectiveWhen})
			if factsErr != nil {
				return errors.Join(workflowErr, factsErr)
			}
			conditionContext.ChecksumChanged = facts.ChecksumChanged
			conditionContext.TimestampChanged = facts.TimestampChanged
			conditionContext.PreconditionsSuccess = facts.PreconditionsSuccess
			conditionContext.Sources = facts.Sources
			conditionContext.Artifacts = facts.Artifacts
		}
		runs, err := effectiveWhen.EvaluateWithImplicitSuccessE(conditionContext)
		if err != nil {
			// A condition that can't be evaluated stops the workflow; earlier step failures stay in the error.
			return errors.Join(workflowErr, err)
		}
		if !runs {
			log.Debug("Skipping workflow step, `when` condition did not match", logKeyStep, step.Name)
			if step.When.IsZero() {
				workflowPkg.ReportSkippedImages(step.Name, declared.Artifacts)
			}
			continue
		}
		if renderTiming == freshness.RenderAfterWhen {
			// The step runs regardless of freshness facts, but its rendered inputs still record
			// the sources checksum after it succeeds, and an env template error still fails it.
			ok, renderErr := renderDeclared()
			if renderErr != nil {
				return errors.Join(workflowErr, renderErr)
			}
			if !ok {
				continue
			}
		}
		// Render step label with optional count prefix and progress bar.
		// When progress is enabled, combine label + progress on a single line (no newline).
		// When progress is disabled, only show the label if show.count is enabled; otherwise
		// emit nothing so default output stays backward compatible (show features are opt-in).
		showCfg := stepPkg.GetShowConfig(&step, workflowDefinition)
		label := stepPkg.FormatStepLabel(&step, workflowDefinition, stepIdx, totalSteps)
		if progressRenderer.IsEnabled() {
			progressRenderer.Update(stepIdx+1, step.Name)
			progressRenderer.RenderWithLabel(label) // No newline - will be cleared.
		} else if stepPkg.ShowCount(showCfg) {
			ui.Writeln(label)
		}

		command := strings.TrimSpace(step.Command)

		log.Debug("Executing workflow step", logKeyStep, stepIdx, "name", step.Name, "command", command)

		// Resolve step-variable templates in workflow/step env values (parity with
		// custom command steps) so a value like `X: "{{ .steps.select.value }}"`
		// is populated before it reaches the subprocess.
		// Env values written with !literal are used exactly as written and never rendered.
		renderStepEnv, literalStepEnv := step.SplitLiteralEnv(step.Env)
		resolvedWorkflowEnv, resolvedStepEnv, err := resolveWorkflowStepEnvs(workflowDefinition.Env, renderStepEnv, baseEnv)
		if err != nil {
			if workflowErr == nil {
				workflowErr = err
			} else {
				workflowErr = errors.Join(workflowErr, err)
			}
			conditionStatus = schema.ConditionPredicateFailure
			continue
		}
		if len(literalStepEnv) > 0 {
			if resolvedStepEnv == nil {
				resolvedStepEnv = make(map[string]string, len(literalStepEnv))
			}
			maps.Copy(resolvedStepEnv, literalStepEnv)
		}

		// Prepare environment variables: start with baseEnv (system + global + toolchain).
		// Then merge workflow-level, persistent env-step, and step-level env vars.
		// If identity is specified, also authenticate and add credentials.
		stepEnv, err := prepareStepEnvironment(envCtx, baseEnv, environmentIdentity, step.Name, authManager, resolvedWorkflowEnv, persistentEnv, resolvedStepEnv, StepDeliversEnvironment(commandType))
		if err != nil {
			if workflowErr == nil {
				workflowErr = err
			} else {
				workflowErr = errors.Join(workflowErr, err)
			}
			conditionStatus = schema.ConditionPredicateFailure
			continue
		}
		workDir := stepWorkDir

		// Clear progress line and re-render as permanent record before step execution.
		// This ensures progress line appears as header, then step output below it.
		if progressRenderer.IsEnabled() {
			ui.ClearLine()
			progressRenderer.RenderPermanent(label)
		}

		// Reject unknown step types before opening a log group so the precise
		// validation error is returned directly (not wrapped as a step failure).
		if commandType != "shell" &&
			commandType != schema.TaskTypeExec &&
			commandType != "atmos" &&
			commandType != schema.TaskTypeWait &&
			commandType != schema.TaskTypeWaitAll &&
			commandType != schema.TaskTypeCancel &&
			commandType != schema.TaskTypeParallel &&
			commandType != schema.TaskTypeMatrix &&
			!stepPkg.IsExtendedStepType(commandType) {
			return stepPkg.UnsupportedStepTypeBuilder(fmt.Sprintf("workflow `%s`", workflow), step.Name, commandType).
				WithTitle(WorkflowErrTitle).
				WithContext("workflow", workflow).
				WithExitCode(1).
				Err()
		}

		// Resolve step-variable templates ({{ .steps.* }} / {{ .env.* }} /
		// {{ .flags.* }}) in inline command-bearing steps (shell/atmos/exec) so a
		// value captured by an earlier step reaches the command — parity with
		// custom command steps.
		// A command written with !literal is used exactly as written.
		if workflowCommandSupportsTemplating(commandType) && !step.IsLiteral("command") {
			resolvedCommand, resolveErr := resolveWorkflowStepCommand(command, stepEnv)
			if resolveErr != nil {
				// errors.Join ignores a nil left operand, so this both starts and
				// accumulates the workflow error without an extra nil check.
				workflowErr = errors.Join(workflowErr, resolveErr)
				conditionStatus = schema.ConditionPredicateFailure
				continue
			}
			command = resolvedCommand
		}

		// If this step will be enclosed in a CI log group, mark the subprocess
		// environment so a nested `atmos` invocation skips unsupported nested
		// grouping.
		if commandType != schema.TaskTypeExec && ci.ShouldPropagateLogGroupSentinel(&atmosConfig, ci.DimensionStep) {
			stepEnv = append(stepEnv, ci.LogGroupSentinelEnv())
		}

		var commandResult *stepPkg.StepResult
		// commandExpect holds the compiled `expect:` of a shell step. Each attempt checks it after
		// the command exits 0; a mismatch is retried only when the step sets `retry:`.
		var commandExpect *expect.Matcher
		runCommandStep := func(run func(stdout, stderr io.Writer) error) error {
			var runErr error
			commandResult, runErr = stepPkg.ExecuteExpectedCommandResult(step.Name, commandExpect, run)
			return stepPkg.WithStepOutput(runErr, commandResult)
		}
		// One option set for every extended-step call below so toolchain PATH and the
		// auth manager are never dropped on any dispatch path.
		extendedOpts := extendedStepOptions{
			Identity:             stepIdentity,
			DryRun:               dryRun,
			FinalStack:           finalStack,
			AtmosConfig:          &atmosConfig,
			ToolchainPATH:        tenv.PATH(),
			AuthManager:          authManager,
			ComponentAuthManager: componentAuthManager(authManager, authNeed),
			EnvironmentIdentity:  environmentIdentity,
		}
		// stepVars returns the variables a templated `timeout:` or `output:` renders against, so
		// shell, atmos, container, and script steps all resolve them the same way.
		stepVars := func() *stepPkg.Variables {
			return prepareExtendedStepExecutor(workflowDefinition, stepEnv, extendedOpts)
		}
		// Render a templated `output:` once, up front, so every command path (shell, atmos,
		// container, script) reads the same mode; an unknown rendered mode fails the step instead of
		// silently running with the default.
		var outputVars *stepPkg.Variables
		if stepDelims.Contains(step.Output) {
			outputVars = stepVars()
		}
		if outputErr := stepPkg.ApplyStepOutputMode(&step, outputVars); outputErr != nil {
			workflowErr = errors.Join(workflowErr, outputErr)
			conditionStatus = schema.ConditionPredicateFailure
			continue
		}
		// stepRecord is set before executeStep runs when the step records its freshness state.
		var stepRecord *workflowPkg.StepRecord
		executeStep := func() error {
			// The step's work runs under the deadline its freshness record started, if any, so the
			// artifact lock wait and the work share one `timeout:`.
			stepParentCtx := stepRecord.Context(context.Background())
			// Background steps (start/wait/wait-all/cancel) are coordinated by the
			// run-scoped registry; everything else falls through to the normal switch.
			handled := true
			switch {
			case step.BackgroundAsync:
				// Start the container service or shell process detached (non-blocking): consecutive
				// background steps come up concurrently. Readiness is enforced by the implicit gate
				// before the next foreground step (and by `wait`/`wait-all`).
				var bgStep *schema.WorkflowStep
				bgStep, err = workflowPkg.PrepareBackgroundStep(workflowDefinition, &step, command, workDir, func(raw string) (string, error) {
					return stepVars().ResolveStepField(&step, "timeout", raw)
				})
				if err == nil {
					err = workflowPkg.StartBackground(runCtx, bgRegistry, bgRunner, bgStep, stepEnv)
				}
			case commandType == schema.TaskTypeWait:
				err = workflowPkg.WaitBackground(runCtx, bgRegistry, step.For)
				if err == nil {
					for _, name := range step.For {
						bgGated[name] = true
					}
				}
			case commandType == schema.TaskTypeWaitAll:
				err = workflowPkg.WaitAllBackground(runCtx, bgRegistry)
				if err == nil {
					for _, name := range bgRegistry.Names() {
						bgGated[name] = true
					}
				}
			case commandType == schema.TaskTypeCancel:
				err = workflowPkg.CancelBackground(runCtx, bgRegistry, step.For)
				for _, name := range step.For {
					delete(bgGated, name)
				}
			default:
				handled = false
			}

			// Implicit readiness gate: before running a foreground step, block until every
			// background service started so far is healthy. Already-gated services are skipped.
			// The gate counts against the step's own `timeout:`, whether or not the step records
			// freshness, and still ends when the run is interrupted.
			if !handled && err == nil {
				gateCtx, releaseGate := stepRecord.Bound(runCtx)
				err = workflowPkg.GatePendingBackground(gateCtx, bgRegistry, bgGated)
				releaseGate()
			}

			switch {
			case handled:
				// already executed above
			case err != nil:
				// A failed readiness gate skips this step's foreground work; the error
				// handler below reports it.
			case commandType == schema.TaskTypeParallel, commandType == schema.TaskTypeMatrix:
				err = executeWorkflowControlStep(stepParentCtx, &workflowControlContext{
					atmosConfig:          atmosConfig,
					workflowDefinition:   workflowDefinition,
					dryRun:               dryRun,
					commandLineStack:     commandLineStack,
					commandLineTags:      commandFilters.tags,
					commandLineLabels:    commandFilters.labels,
					commandLineIdentity:  stepIdentity,
					baseEnv:              stepRecord.WithEnv(baseEnv),
					persistentEnv:        persistentEnv,
					authManager:          authManager,
					componentAuthManager: componentAuthManager(authManager, authNeed),
				}, &steps[stepIdx])
			case commandType == "shell":
				// Render command before execution if show.command is enabled.
				// Steps with tty/interactive attach the user's terminal; plain
				// steps keep the existing masked shell-interpreter behavior.
				stepPkg.RenderCommand(&step, workflowDefinition, command)
				commandName := fmt.Sprintf("%s-step-%d", workflow, stepIdx)
				// A bad `expect` fails the step before the command runs.
				commandExpect, err = stepPkg.CompileCommandExpect(&step)
				if err != nil {
					break
				}
				if dryRun {
					// A dry run does not run the command, so there is no output to check.
					commandExpect = nil
				}
				switch {
				case workflowPkg.StepContainerOverride(&step):
					// One deadline bounds the whole step, retries and backoff included.
					err = stepPkg.RunWithStepRetry(stepParentCtx, &step, stepVars(), func(stepCtx context.Context) error {
						return runCommandStep(func(stdout, stderr io.Writer) error {
							return workflowPkg.RunStepContainerOverride(stepCtx, &workflowPkg.ContainerStepParams{
								Workflow:      workflow,
								WorkflowPath:  workflowPath,
								BasePath:      atmosConfig.BasePath,
								WorkflowDef:   workflowDefinition,
								Step:          &step,
								HostWorkDir:   workDir,
								Command:       command,
								StepEnv:       stepEnv,
								RuntimeEnv:    stepEnv,
								DryRun:        dryRun,
								StdoutCapture: stdout,
								StderrCapture: stderr,
							})
						})
					})
				case workflowDefinition.Container != nil && workflowDefinition.Container.IsEnabled() && !workflowPkg.StepContainerDisabled(&step):
					if activeContainer == nil {
						activeContainer, err = workflowPkg.StartWorkflowContainer(stepParentCtx, &workflowPkg.ContainerStepParams{
							Workflow:     workflow,
							WorkflowPath: workflowPath,
							BasePath:     atmosConfig.BasePath,
							WorkflowDef:  workflowDefinition,
							RuntimeEnv:   stepEnv,
							DryRun:       dryRun,
						})
						if err != nil {
							break
						}
					}
					err = stepPkg.RunWithStepRetry(stepParentCtx, &step, stepVars(), func(stepCtx context.Context) error {
						return runCommandStep(func(stdout, stderr io.Writer) error {
							return activeContainer.ExecShell(stepCtx, &workflowPkg.ContainerStepParams{
								Step:          &step,
								WorkflowDef:   workflowDefinition,
								HostWorkDir:   workDir,
								Command:       command,
								StepEnv:       stepEnv,
								StdoutCapture: stdout,
								StderrCapture: stderr,
							})
						})
					})
				default:
					// The step's timeout cancels the shell command through the context.
					err = stepPkg.RunWithStepDeadline(stepParentCtx, &step, stepVars(), func(shellCtx context.Context) error {
						shellCtx = auth.WithCredentialLaunch(shellCtx, authManager, environmentIdentity)
						return stepPkg.RetryWithConditions(shellCtx, step.Retry, func() error {
							return runCommandStep(func(stdoutCapture, stderrCapture io.Writer) error {
								return process.RunShellStep(shellCtx, &process.ShellSessionSpec{
									Command:     command,
									Name:        commandName,
									Dir:         workDir,
									Env:         stepEnv,
									TTY:         step.Tty,
									Interactive: step.Interactive,
									DryRun:      dryRun,
									Launch:      guard.LaunchWithCredentials,
								}, func() error {
									writer := stepPkg.NewCommandOutputWriter(&step, workflowDefinition)
									_, _, runErr := writer.ExecuteWithIO(func(stdout, stderr io.Writer) error {
										return executeShellMasked(&ExecuteShellSpec{
											Context: shellCtx, Command: command, Name: commandName, Dir: workDir, EnvVars: writer.ChildEnvironment(stepEnv), DryRun: dryRun,
											Launch: guard.LaunchWithCredentials,
										}, stdout, stderr, stdoutCapture, stderrCapture)
									})
									return runErr
								})
							})
						})
					})
				}
			case commandType == schema.TaskTypeExec:
				// Replace the Atmos process with the command (shell exec semantics).
				// Validated earlier to be the final step; no retry wrapper (the
				// process is replaced, so a retry could never run).
				stepPkg.RenderCommand(&step, workflowDefinition, command)
				err = executeWorkflowReplacement(auth.WithCredentialLaunch(context.Background(), authManager, environmentIdentity),
					&process.ExecSpec{Command: command, Name: fmt.Sprintf("%s-step-%d", workflow, stepIdx), Dir: ".", Env: stepEnv, DryRun: dryRun},
					workflowVars.FlushArtifactReport)
			case commandType == "atmos":
				// Parse command using shell.Fields for proper quote handling.
				// This correctly handles arguments like -var="foo=bar" by stripping quotes.
				args, parseErr := shell.Fields(command, nil)
				if parseErr != nil {
					log.Debug("Shell parsing failed, falling back to strings.Fields", "error", parseErr, "command", command)
					args = strings.Fields(command)
				}

				args = workflowPkg.AppendAtmosStepFlags(args, workflowPkg.AtmosStepFlags{
					Stack:  finalStack,
					Tags:   commandFilters.tags,
					Labels: commandFilters.labels,
				})
				if finalStack != "" {
					log.Debug("Using stack", "stack", finalStack)
				}

				// Build display command from the final arguments so it matches execution.
				displayCmd := "atmos " + strings.Join(args, " ")
				// Render command before execution if show.command is enabled.
				stepPkg.RenderCommand(&step, workflowDefinition, displayCmd)

				ui.Infof("Executing command: `atmos %s`", command)
				// The step's timeout cancels the atmos subprocess through the context.
				err = stepPkg.RunWithStepDeadline(stepParentCtx, &step, stepVars(), func(atmosCtx context.Context) error {
					atmosCtx = auth.WithCredentialLaunch(atmosCtx, authManager, environmentIdentity)
					return stepPkg.RetryWithConditions(atmosCtx, step.Retry, func() error {
						return runCommandStep(func(stdoutCapture, stderrCapture io.Writer) error {
							writer := stepPkg.NewCommandOutputWriter(&step, workflowDefinition)
							_, _, runErr := writer.ExecuteWithIO(func(stdout, stderr io.Writer) error {
								return ExecuteShellCommand(
									atmosConfig, "atmos", args, ".", stepEnv, dryRun, "",
									WithProcessContext(atmosCtx), WithStdoutCapture(stdoutCapture), WithStderrCapture(stderrCapture),
									WithProcessStreams(process.Streams{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr}),
									func(options *shellCommandConfig) { options.Launch = guard.LaunchWithCredentials },
								)
							})
							return writer.MarkNestedAtmosFailure(runErr)
						})
					})
				})
			default:
				// Check if this is an extended step type (input, confirm, choose, etc.).
				if !stepPkg.IsExtendedStepType(commandType) {
					return stepPkg.UnsupportedStepTypeBuilder(fmt.Sprintf("workflow `%s`", workflow), step.Name, commandType).
						WithTitle(WorkflowErrTitle).
						WithContext("workflow", workflow).
						WithExitCode(1).
						Err()
				}
				if commandType == schema.TaskTypeScript {
					// A script that runs a source file becomes an inline body, so the container
					// paths below receive its text.
					if err = stepPkg.MaterializeScriptSource(&step, workDir, func(value string) (string, error) {
						return resolveWorkflowStepCommand(value, stepEnv)
					}); err != nil {
						break
					}
					// Container checks and the container command must see the effective
					// interpreter, not a raw template that could hide an embedded one.
					if err = workflowPkg.RenderScriptInterpreter(&step, func(value string) (string, error) {
						return resolveWorkflowStepCommand(value, stepEnv)
					}, workflowPkg.WithEmbeddedDelimiters(stepDelims)); err != nil {
						break
					}
					stepPkg.RenderCommand(&step, workflowDefinition, process.FormatScriptDisplay(step.Interpreter, step.Script))
					switch {
					case workflowPkg.StepContainerOverride(&step):
						// One deadline bounds the whole step, retries and backoff included.
						err = stepPkg.RunWithStepRetry(stepParentCtx, &step, stepVars(), func(stepCtx context.Context) error {
							return workflowPkg.RunStepContainerOverride(stepCtx, &workflowPkg.ContainerStepParams{
								Workflow:     workflow,
								WorkflowPath: workflowPath,
								BasePath:     atmosConfig.BasePath,
								WorkflowDef:  workflowDefinition,
								Step:         &step,
								HostWorkDir:  workDir,
								Command:      process.FormatScriptDisplay(step.Interpreter, step.Script),
								StepEnv:      stepEnv,
								RuntimeEnv:   stepEnv,
								DryRun:       dryRun,
							})
						})
					case workflowDefinition.Container != nil && workflowDefinition.Container.IsEnabled() && !workflowPkg.StepContainerDisabled(&step):
						if activeContainer == nil {
							activeContainer, err = workflowPkg.StartWorkflowContainer(stepParentCtx, &workflowPkg.ContainerStepParams{
								Workflow:     workflow,
								WorkflowPath: workflowPath,
								BasePath:     atmosConfig.BasePath,
								WorkflowDef:  workflowDefinition,
								RuntimeEnv:   stepEnv,
								DryRun:       dryRun,
							})
							if err != nil {
								break
							}
						}
						err = stepPkg.RunWithStepRetry(stepParentCtx, &step, stepVars(), func(stepCtx context.Context) error {
							return activeContainer.ExecShell(stepCtx, &workflowPkg.ContainerStepParams{
								Step:        &step,
								WorkflowDef: workflowDefinition,
								HostWorkDir: workDir,
								Command:     process.FormatScriptDisplay(step.Interpreter, step.Script),
								StepEnv:     stepEnv,
							})
						})
					default:
						// The script step handler does not retry itself, so honor `retry:` here
						// exactly like custom commands (cmd/cmd_utils.go) and the container paths above.
						// The step's timeout bounds the whole step, retries included; the handler's own
						// deadline then nests inside it.
						err = stepPkg.RunWithStepRetry(stepParentCtx, &steps[stepIdx], stepVars(), func(stepCtx context.Context) error {
							return executeExtendedStep(stepCtx, &steps[stepIdx], workflowDefinition, stepEnv, extendedOpts)
						})
					}
					break
				}
				if stepPkg.WrapperRetriesStep(commandType) {
					// The handler leaves `retry:` to this wrapper; it keeps the operation identity stable between attempts.
					err = stepPkg.RetryWithConditions(stepParentCtx, steps[stepIdx].Retry, func() error {
						return executeExtendedStep(stepParentCtx, &steps[stepIdx], workflowDefinition, stepEnv, extendedOpts)
					})
					break
				}
				err = executeExtendedStep(stepParentCtx, &steps[stepIdx], workflowDefinition, stepEnv, extendedOpts)
			}
			if err != nil {
				return err
			}
			return stepPkg.StoreCommandResult(workflowVars, step.Name, step.Outputs, commandResult)
		}

		// Wrap each step's output in a collapsible CI log group when grouping is
		// active. Exec steps run bare because a successful Unix exec never returns
		// to close a deferred group.
		// A step that declares inputs or artifacts records its freshness state once it succeeds; a dry
		// run executes nothing, so it records nothing. The record renders the declarations with the
		// environment the step runs with and holds the artifact paths until it is saved, so it hashes
		// the output of this run only.
		var recordErr error
		if !dryRun && (step.Inputs != nil || step.Artifacts != nil) {
			stepRecord, recordErr = workflowPkg.BeginStepRecord(context.Background(), &workflowPkg.StepRecordParams{
				Checker: freshnessChecker, Vars: workflowVars, Env: envpkg.SliceToMap(stepEnv), Declared: writtenDeclared,
				ID:   freshness.StepIdentity{BaseDir: stepWorkDir, StateDir: freshnessStateDir, Scope: freshnessScope, StepName: step.Name},
				Step: &step, StepType: commandType, TimeoutVars: stepVars(),
			})
			if recordErr == nil {
				stepEnv = stepRecord.WithEnv(stepEnv)
			}
		} else {
			// A step with no freshness record still starts its `timeout:` before the readiness gate.
			stepRecord, recordErr = workflowPkg.BeginStepDeadline(context.Background(), &step, commandType, stepVars())
		}
		if recordErr != nil {
			// A record that cannot start, such as an artifact lock wait that reaches the step's
			// timeout, fails the step without running it, so `continue:` still applies below.
			err = recordErr
		} else {
			err = stepRecord.Wrap(stepPkg.RunGroupedForType(&atmosConfig, step.Name, command, commandType, executeStep))
			// Recording failure is logged, not fatal: it must not fail an otherwise-successful step. An
			// artifacts-only step still records an (empty) sources hash, or it reruns forever -- see the
			// RecordSuccess doc comment.
			if recErr := stepRecord.Finish(err == nil); recErr != nil {
				log.Debug("Failed to record freshness state for workflow step", "workflow", workflow, logKeyStep, step.Name, "error", recErr)
			}
		}
		if err != nil {
			// Terminal-handoff steps (tty/interactive/exec) that exit non-zero
			// propagate the code silently, like a shell - don't wrap them in a
			// themed workflow error (which would query the terminal post-session).
			var silentExit errUtils.ExitCodeError
			if errors.As(err, &silentExit) && silentExit.Silent {
				return err
			}
			stepErr := err
			if !errors.Is(err, errUtils.ErrInvalidWorkflowStepType) {
				stepErr = buildWorkflowStepError(err, &workflowStepErrorContext{
					WorkflowPath: workflowPath,
					// Must be the SAME anchor workflowPath was actually joined against
					// (workflow.go), not the raw, always-relative atmosConfig.Workflows.BasePath
					// -- otherwise the TrimPrefix below in buildWorkflowStepError silently fails
					// to strip it whenever workflowPath ends up absolute (e.g. via the
					// precomputed WorkflowsDirAbsolutePath), leaving the resume-command hint
					// showing a garbled path instead of the plain workflow file name.
					WorkflowBasePath: getWorkflowsDirToUse(&atmosConfig),
					Workflow:         workflow,
					StepName:         step.Name,
					Command:          command,
					CommandType:      commandType,
					FinalStack:       finalStack,
					Interpreter:      step.Interpreter,
				})
			}

			// A `continue:` condition that matches this step's own failure forgives it:
			// subsequent steps still run and the overall workflow status is unaffected,
			// mirroring GitHub Actions' continue-on-error. Malformed `continue:` CEL is a
			// hard failure, never silently forgiven.
			continueCtx := workflowPkg.BuildConditionContext(workflow, workflowDefinition, &step, commandLineStack, workflowDefinition.Env)
			continueCtx.Status = schema.ConditionPredicateFailure
			forgiven, continueErr := step.Continue.EvaluateContinueE(continueCtx)
			if continueErr != nil {
				return fmt.Errorf("%w: %w", errUtils.ErrInvalidContinueCondition, continueErr)
			}
			if forgiven {
				log.Warn("Workflow step failed but 'continue' matched; continuing", "workflow", workflow, logKeyStep, step.Name, "error", stepErr)
				continue
			}

			if workflowErr == nil {
				workflowErr = stepErr
			} else {
				workflowErr = errors.Join(workflowErr, stepErr)
			}
			conditionStatus = schema.ConditionPredicateFailure
		}

		if err == nil && commandType == "env" && (step.Export == nil || *step.Export) {
			for key := range step.Vars {
				if value, ok := workflowVars.Env[key]; ok {
					persistentEnv[key] = value
				}
			}
		}
	}

	// Mark progress as done.
	if progressRenderer.IsEnabled() {
		progressRenderer.Done()
	}

	return workflowErr
}

// stepExecutorState holds persistent state for extended step execution within a workflow.
// This allows step results to be passed between steps for variable templating.
//
// KNOWN LIMITATION: this is a single process-wide global, but dependencies.workflows (see
// taskgraph.Run at this file's ExecuteWorkflow call site) can dispatch multiple sibling
// workflow-kind dependency nodes CONCURRENTLY when they share no edge between them. Two such
// ExecuteWorkflow calls running at once both reset/read/write this same global, which can mix
// template results across the concurrently-running workflows. A real per-invocation fix means
// threading a *stepPkg.StepExecutor as an explicit parameter through ExecuteWorkflow and every
// helper that currently reads this global directly (executeExtendedStep,
// workflow_command_templating.go's resolvers, workflow_control_adapter.go's TemplateData/
// StoreResult callbacks) instead of reaching for the package-level var -- removing the global
// entirely. A quick mutex around this var is NOT a safe substitute: wrapping ExecuteWorkflow's
// whole body deadlocks on a multi-level dependency chain (a dependency dispatched while holding
// the lock recursively calls taskgraph.Run for ITS OWN siblings, whose dispatch goroutines then
// block forever trying to acquire the same non-reentrant lock the parent is holding), and a
// narrower lock/unlock/relock around just the dependency-resolution call leaves a stale-pointer
// race window (a captured `workflowVars := stepExecutorState.Variables()` reference can diverge
// from what the global points to after a concurrent sibling's reset, so some of a workflow's own
// step code reads the old instance while other code re-reads the global and gets a different
// one). Command-kind dependencies do not have this problem: dependencies.commands dispatches
// in-process against Cobra's own per-command flag/context state (see
// pkg/taskgraph/adapters/cobra_command.go), not this shared executor.
var stepExecutorState *stepPkg.StepExecutor

// stepExecutorVariables returns the shared step executor's variables, or nil before the executor
// is initialized.
func stepExecutorVariables() *stepPkg.Variables {
	if stepExecutorState == nil {
		return nil
	}
	return stepExecutorState.Variables()
}

// workflowStepFreshnessEnv returns a workflow step's freshness environment, assembled by
// prepareStepEnvironment exactly as the step's execution environment is (PATH merging and identity
// credentials included). The caller's value is copied, not modified.
func workflowStepFreshnessEnv(ctx context.Context, commandType string, step *schema.WorkflowStep, authManager auth.AuthManager, base *workflowPkg.WorkflowFreshnessEnv) *workflowPkg.WorkflowFreshnessEnv {
	env := *base
	env.PrepareEnv = func(identity string, workflowEnv, persistentEnv, stepEnv map[string]string) ([]string, error) {
		return prepareStepEnvironment(ctx, env.BaseEnv, identity, step.Name, authManager, workflowEnv, persistentEnv, stepEnv, StepDeliversEnvironment(commandType))
	}
	return &env
}

type extendedStepOptions struct {
	Identity      string
	DryRun        bool
	FinalStack    string
	AtmosConfig   *schema.AtmosConfiguration
	ToolchainPATH string
	AuthManager   auth.AuthManager
	// ComponentAuthManager is the auth manager the step's component lookups use (see
	// componentAuthManager).
	ComponentAuthManager auth.AuthManager
	EnvironmentIdentity  string
}

// componentAuthManager returns the auth manager component lookups (script and component-info
// resolvers) use. When a step on the success path or the command line selects an identity, every
// step shares the manager, as before. When only nested children or failure handlers select
// identities, the manager exists only to prepare their credentials: component lookups get none,
// as when no manager was created for such workflows, so a lookup never uses an auth context
// another step authenticated and each component's own auth configuration applies.
func componentAuthManager(manager auth.AuthManager, need workflowPkg.AuthNeed) auth.AuthManager {
	if need == workflowPkg.AuthNeeded {
		return manager
	}
	return nil
}

// executeExtendedStep runs an extended step type (input, confirm, choose, etc.).
func executeExtendedStep(ctx context.Context, workflowStep *schema.WorkflowStep, workflow *schema.WorkflowDefinition, envVars []string, opts extendedStepOptions) error {
	prepareExtendedStepExecutor(workflow, envVars, opts)

	// Execute the step.
	stepCopy := *workflowStep
	if stepCopy.Type == "publish" && opts.Identity != "" {
		stepCopy.Identity = opts.Identity
	}
	stepCopy.DryRun = opts.DryRun
	stepCopy.Stack = opts.FinalStack
	// Extended step types (archive, file, junit, workdir, container, ...) resolve
	// their own relative fields against step.WorkingDirectory only; unlike the
	// shell/exec/atmos dispatch path above, they never see the workflow-level
	// working_directory default. Fall back to it here (base_path-anchored, same
	// as the shell path) so a workflow-level default actually applies to every
	// step type, matching its documented "default working directory for all
	// steps" behavior instead of silently falling back to the process cwd.
	if strings.TrimSpace(stepCopy.WorkingDirectory) == "" && opts.AtmosConfig != nil {
		if workDir := workflowPkg.CalculateWorkingDirectory(workflow, &stepCopy, opts.AtmosConfig.BasePath); workDir != "" {
			stepCopy.WorkingDirectory = workDir
		}
	}
	launchCtx := auth.WithCredentialLaunch(ctx, opts.AuthManager, opts.EnvironmentIdentity)
	_, err := stepExecutorState.Execute(launchCtx, &stepCopy)
	return err
}

func executeWorkflowReplacement(ctx context.Context, spec *process.ExecSpec, flush func()) error {
	defer perf.Track(nil, "exec.executeWorkflowReplacement")()

	if spec.DryRun {
		flush()
		return process.ReplaceShellSession(spec)
	}
	env := spec.Env
	if len(env) == 0 {
		env = nil
	}
	return guard.LaunchWithCredentials(ctx, env, func(checked []string) error {
		// A successful replacement skips the deferred artifact flush.
		flush()
		spec.Env = checked
		return process.ReplaceShellSession(spec)
	})
}

// prepareExtendedStepExecutor initializes or reuses the shared step executor and loads the
// workflow context, scanner context, step environment, and stack flag the step will run with.
// It is idempotent, so callers that need the executor's variables before executeExtendedStep
// (to render a templated `timeout:`) can call it first.
func prepareExtendedStepExecutor(workflow *schema.WorkflowDefinition, envVars []string, opts extendedStepOptions) *stepPkg.Variables {
	// Initialize or reuse step executor.
	if stepExecutorState == nil {
		stepExecutorState = stepPkg.NewStepExecutor()
	}

	// Set workflow context for output mode inheritance.
	stepExecutorState.SetWorkflow(workflow)
	configureStepScannerContext(stepExecutorState.Variables(), opts.AtmosConfig, opts.ToolchainPATH, opts.ComponentAuthManager)

	// Auth preparation returns a complete environment and can remove
	// previously inherited credential variables.
	if opts.AuthManager != nil && opts.EnvironmentIdentity != "" {
		stepExecutorState.Variables().Env = envpkg.SliceToMap(envVars)
	}

	// Add environment variables to the executor.
	for _, env := range envVars {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 {
			stepExecutorState.SetEnv(parts[0], parts[1])
		}
	}
	// Always set (or clear) the stack flag so a stackless step does not
	// inherit a stale value from a prior step in the same workflow.
	stepExecutorState.SetFlag("stack", opts.FinalStack)
	return stepExecutorState.Variables()
}

func configureStepScannerContext(vars *stepPkg.Variables, atmosConfig *schema.AtmosConfiguration, toolchainPATH string, authManager auth.AuthManager) {
	if vars == nil {
		return
	}
	vars.SetAtmosConfig(atmosConfig)
	vars.SetToolchainPATH(toolchainPATH)
	vars.SetScriptComponentInfoResolver(ScriptComponentInfoResolver(atmosConfig, authManager))
	vars.SetComponentInfoResolver(func(_ context.Context, component, stack, componentType string) (*schema.ConfigAndStacksInfo, error) {
		info := schema.ConfigAndStacksInfo{
			ComponentFromArg: component,
			ComponentType:    componentType,
			StackFromArg:     stack,
			Stack:            stack,
		}
		stackConfig, err := config.InitCliConfig(info, true)
		if err != nil {
			return nil, err
		}
		var authForStack auth.AuthManager
		if stackConfig.CliConfigPath == atmosConfig.CliConfigPath {
			authForStack = authManager
		}
		resolved, err := ProcessStacks(&stackConfig, info, true, true, false, nil, authForStack)
		if err != nil {
			return nil, err
		}
		return &resolved, nil
	})
}

// ResetStepExecutorState resets the step executor state.
// This should be called at the start of a new workflow execution.
func ResetStepExecutorState() {
	stepExecutorState = nil
}

// initStepExecutorWithStages initializes the step executor with stage count.
// This must be called before executing any steps so stage steps know the total.
func initStepExecutorWithStages(workflow *schema.WorkflowDefinition) {
	if stepExecutorState == nil {
		stepExecutorState = stepPkg.NewStepExecutor()
	}
	totalStages := stepPkg.CountStages(workflow)
	stepExecutorState.Variables().SetTotalStages(totalStages)
}

// buildWorkflowFlagsMap builds a map of workflow flags for display in the header.
func buildWorkflowFlagsMap(stack, identity string, dryRun bool, fromStep string) map[string]string {
	flags := make(map[string]string)
	if stack != "" {
		flags["stack"] = stack
	}
	if identity != "" {
		flags["identity"] = identity
	}
	if dryRun {
		flags["dry-run"] = "true"
	}
	if fromStep != "" {
		flags["from-step"] = fromStep
	}
	return flags
}

// ExecuteDescribeWorkflows executes `atmos describe workflows` command.
func ExecuteDescribeWorkflows(
	atmosConfig schema.AtmosConfiguration,
) ([]schema.DescribeWorkflowsItem, map[string][]string, map[string]schema.WorkflowManifest, error) {
	defer perf.Track(&atmosConfig, "exec.ExecuteDescribeWorkflows")()

	listResult := []schema.DescribeWorkflowsItem{}
	mapResult := make(map[string][]string)
	allResult := make(map[string]schema.WorkflowManifest)

	if atmosConfig.Workflows.BasePath == "" {
		return nil, nil, nil, errUtils.ErrWorkflowBasePathNotConfigured
	}

	// If `workflows.base_path` is a relative path, resolve it via getWorkflowsDirToUse
	// (prefers the precomputed WorkflowsDirAbsolutePath over the raw, possibly still-relative
	// atmosConfig.BasePath -- same bug shape cloudposse/atmos#2864 fixed for the top-level
	// base_path itself).
	var workflowsDir string
	if u.IsPathAbsolute(atmosConfig.Workflows.BasePath) {
		workflowsDir = atmosConfig.Workflows.BasePath
	} else {
		workflowsDir = getWorkflowsDirToUse(&atmosConfig)
	}

	isDirectory, err := u.IsDirectory(workflowsDir)
	if err != nil || !isDirectory {
		return nil, nil, nil, fmt.Errorf("%w: '%s'. Review 'workflows.base_path' in 'atmos.yaml'",
			errUtils.ErrWorkflowDirectoryDoesNotExist, displayPath(workflowsDir))
	}

	files, err := u.GetAllYamlFilesInDir(workflowsDir)
	if err != nil {
		// Report workflowsDir (the directory actually searched), not the raw, possibly-relative
		// atmosConfig.Workflows.BasePath, which can silently differ from where Atmos looked.
		return nil, nil, nil, fmt.Errorf("%w: '%s' defined in 'workflows.base_path' in 'atmos.yaml': %w",
			errUtils.ErrReadDirectory, displayPath(workflowsDir), err)
	}

	for _, f := range files {
		var workflowPath string
		if u.IsPathAbsolute(atmosConfig.Workflows.BasePath) {
			workflowPath = filepath.Join(atmosConfig.Workflows.BasePath, f)
		} else {
			workflowPath = filepath.Join(getWorkflowsDirToUse(&atmosConfig), f)
		}

		fileContent, err := os.ReadFile(workflowPath)
		if err != nil {
			// Skip files that can't be read (permission issues, etc.).
			log.Warn("Skipping workflow file", "file", f, "error", err)
			continue
		}

		workflowManifest, err := workflowPkg.LoadManifest(&atmosConfig, workflowPath, fileContent)
		if err != nil {
			// Skip files that can't be parsed as YAML.
			log.Warn("Skipping invalid workflow file", "file", f, "error", err)
			continue
		}

		if workflowManifest.Workflows == nil {
			// Skip files without the workflows key.
			log.Warn("Skipping workflow file without 'workflows:' key", "file", f)
			continue
		}

		workflowConfig := workflowManifest.Workflows
		allWorkflowsInFile := lo.Keys(workflowConfig)
		sort.Strings(allWorkflowsInFile)

		// Check if the workflow steps have the `name` attribute
		lo.ForEach(allWorkflowsInFile, func(item string, _ int) {
			workflowDefinition := workflowConfig[item]
			checkAndGenerateWorkflowStepNames(&workflowDefinition)
		})

		mapResult[f] = allWorkflowsInFile
		allResult[f] = workflowManifest
	}

	for k, v := range mapResult {
		for _, w := range v {
			listResult = append(listResult, schema.DescribeWorkflowsItem{
				File:     k,
				Workflow: w,
			})
		}
	}

	return listResult, mapResult, allResult, nil
}

// WorkflowMatch represents a workflow found during auto-discovery.
type WorkflowMatch struct {
	File        string // Workflow file name (e.g., "networking.yaml")
	Name        string // Workflow name (e.g., "deploy-all")
	Description string // Workflow description (if available)
}

// findWorkflowAcrossFiles searches for a workflow by name across all workflow files.
// Returns a list of matching workflows with their file locations.
func findWorkflowAcrossFiles(workflowName string, atmosConfig *schema.AtmosConfiguration) ([]WorkflowMatch, error) {
	defer perf.Track(atmosConfig, "exec.findWorkflowAcrossFiles")()

	listResult, _, allWorkflows, err := ExecuteDescribeWorkflows(*atmosConfig)
	if err != nil {
		return nil, err
	}

	var matches []WorkflowMatch
	for _, item := range listResult {
		if item.Workflow == workflowName {
			// Get description if available.
			description := ""
			if manifest, ok := allWorkflows[item.File]; ok {
				if workflowDef, ok := manifest.Workflows[workflowName]; ok {
					description = workflowDef.Description
				}
			}

			matches = append(matches, WorkflowMatch{
				File:        item.File,
				Name:        workflowName,
				Description: description,
			})
		}
	}

	return matches, nil
}

// promptForWorkflowFile shows an interactive selector for choosing a workflow file.
// Uses the Huh library with Atmos theme (same pattern as identity selector).
func promptForWorkflowFile(matches []WorkflowMatch) (string, error) {
	defer perf.Track(nil, "exec.promptForWorkflowFile")()

	if len(matches) == 0 {
		return "", ErrNoWorkflowFilesToSelect
	}

	// Check if we're in a TTY environment.
	if !term.IsTTYSupportForStdin() || telemetry.IsCI() {
		return "", ErrNonTTYWorkflowSelection
	}

	// Sort matches alphabetically by file name for consistent ordering.
	sortedMatches := make([]WorkflowMatch, len(matches))
	copy(sortedMatches, matches)
	sort.Slice(sortedMatches, func(i, j int) bool {
		return sortedMatches[i].File < sortedMatches[j].File
	})

	// Build options for the selector.
	// Each option shows the file name with description if available.
	options := make([]huh.Option[string], len(sortedMatches))
	for i, match := range sortedMatches {
		label := match.File
		if match.Description != "" {
			label = fmt.Sprintf("%s - %s", match.File, match.Description)
		}
		options[i] = huh.NewOption(label, match.File)
	}

	var selectedFile string

	// Create custom keymap that adds ESC to quit keys.
	keyMap := huh.NewDefaultKeyMap()
	keyMap.Quit = key.NewBinding(
		key.WithKeys("ctrl+c", "esc"),
		key.WithHelp("ctrl+c/esc", "quit"),
	)

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(fmt.Sprintf("Multiple workflows found with name '%s'. Please choose:", sortedMatches[0].Name)).
				Description("Press ctrl+c or esc to exit").
				Options(options...).
				Value(&selectedFile),
		),
	).WithKeyMap(keyMap).WithTheme(uiutils.NewAtmosHuhTheme())

	if err := form.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf("workflow selection failed: %w", err)
	}

	return selectedFile, nil
}

func checkAndGenerateWorkflowStepNames(workflowDefinition *schema.WorkflowDefinition) {
	generateWorkflowStepNames(workflowDefinition.Steps, "")
}

func generateWorkflowStepNames(steps []schema.WorkflowStep, parent string) {
	for index := range steps {
		step := &steps[index]
		if step.Name == "" {
			if parent == "" {
				step.Name = fmt.Sprintf("step%d", index+1)
			} else {
				step.Name = fmt.Sprintf("%s_step%d", parent, index+1)
			}
		}
		if len(step.Steps) > 0 {
			generateWorkflowStepNames(step.Steps, step.Name)
		}
	}
}

func ExecuteWorkflowUI(atmosConfig schema.AtmosConfiguration) (string, string, string, error) {
	defer perf.Track(&atmosConfig, "exec.ExecuteWorkflowUI")()

	_, _, allWorkflows, err := ExecuteDescribeWorkflows(atmosConfig)
	if err != nil {
		return "", "", "", err
	}

	// Start the UI
	app, err := w.Execute(allWorkflows)
	_ = data.Writeln("")
	if err != nil {
		return "", "", "", err
	}

	selectedWorkflowFile := app.GetSelectedWorkflowFile()
	selectedWorkflow := app.GetSelectedWorkflow()
	selectedWorkflowStep := app.GetSelectedWorkflowStep()

	// If the user quit the UI, exit
	if app.ExitStatusQuit() || selectedWorkflowFile == "" || selectedWorkflow == "" {
		return "", "", "", nil
	}

	c := fmt.Sprintf("atmos workflow %s --file %s --from-step \"%s\"", selectedWorkflow, selectedWorkflowFile, selectedWorkflowStep)
	log.Info("Executing", "command", c)

	return selectedWorkflowFile, selectedWorkflow, selectedWorkflowStep, nil
}
