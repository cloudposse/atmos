package terraform

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/broker"
	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/component/execution"
	"github.com/cloudposse/atmos/pkg/component/terragruntexec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependencies"
	log "github.com/cloudposse/atmos/pkg/logger"
	metricsprocess "github.com/cloudposse/atmos/pkg/metrics/process"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/proexec"
	// Import backend provisioner to register S3 provisioner.
	_ "github.com/cloudposse/atmos/pkg/provisioner/backend"
	_ "github.com/cloudposse/atmos/pkg/provisioner/lock"   // Register after-init provider locking.
	_ "github.com/cloudposse/atmos/pkg/provisioner/source" // Register component source provisioning.
	"github.com/cloudposse/atmos/pkg/schema"
	tfcache "github.com/cloudposse/atmos/pkg/terraform/cache"
	tfoutput "github.com/cloudposse/atmos/pkg/terraform/output"
	tfplugin "github.com/cloudposse/atmos/pkg/terraform/plugin"
)

const (
	terraformPluginCacheDirEnv              = tfplugin.CacheDirEnv
	terraformPluginCacheMayBreakLockFileEnv = tfplugin.CacheMayBreakLockFileEnv

	// BeforeTerraformInitEvent is the hook event name for provisioners that run before terraform init.
	// This matches the hook event registered by backend provisioners in pkg/provisioner/backend/backend.go.
	// See pkg/hooks/event.go (hooks.BeforeTerraformInit) for the canonical definition.
	beforeTerraformInitEvent = "before.terraform.init"

	// AfterTerraformInitEvent is the hook event name for provisioners that run after a
	// successful terraform init (e.g. the multi-platform providers-lock hook in
	// pkg/provisioner/lock). It is dispatched with a TerraformExecContext so the provisioner
	// can run a terraform subcommand against the live env, RC, and working directory.
	afterTerraformInitEvent = "after.terraform.init"

	subcommandApply         = "apply"
	subcommandDeploy        = "deploy"
	subcommandInit          = "init"
	subcommandWorkspace     = "workspace"
	subcommandProvidersLock = "providers-lock"

	autoApproveFlag           = "-auto-approve"
	outFlag                   = "-out"
	varFileFlag               = "-var-file"
	skipTerraformLockFileFlag = "--skip-lock-file"
	forceFlag                 = "--force"
	everythingFlag            = "--everything"
	detailedExitCodeFlag      = "-detailed-exitcode"
	lockTimeoutFlag           = "-lock-timeout"
	lockFlag                  = "-lock"
	parallelismFlag           = "-parallelism"
	refreshFlag               = "-refresh"
	compactWarningsFlag       = "-compact-warnings"
	// Terraform's -detailed-exitcode documents this as "succeeded, there is a
	// diff", distinct from 0 (no changes) and 1 (error).
	detailedExitCodeChangesDetected = 2
	logFieldComponent               = "component"
	dirPermissions                  = 0o755
)

// resolveAndInstallToolchainDeps resolves and installs toolchain dependencies for a terraform component.
// Returns the ToolchainEnvironment for resolving executable paths downstream.
func resolveAndInstallToolchainDeps(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*dependencies.ToolchainEnvironment, error) {
	defer perf.Track(atmosConfig, "exec.resolveAndInstallToolchainDeps")()

	tenv, err := dependencies.ForComponent(atmosConfig, "terraform", info.StackSection, info.ComponentSection)
	if err != nil {
		return nil, err
	}

	return tenv, nil
}

// startManagedTerraformCache starts the registry cache for this execution and returns
// its cleanup. It returns a no-op cleanup when caching is disabled or when the caller
// owns the cache lifecycle (info.TerraformCacheExternal, e.g. a graph-backed bulk run
// sharing one proxy across components). On a trust failure the proxy is closed before
// returning so it does not leak.
func startManagedTerraformCache(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*tfcache.Setup, func(), error) {
	defer perf.Track(atmosConfig, "exec.startManagedTerraformCache")()

	if info.TerraformCacheExternal {
		return nil, func() {}, nil
	}
	setup, cleanup, err := tfcache.StartForExecution(context.Background(), atmosConfig)
	if err != nil {
		return nil, func() {}, err
	}
	if setup == nil {
		return nil, cleanup, nil
	}
	info.TerraformCache = setup
	return setup, cleanup, nil
}

// execute runs the Terraform component lifecycle behind the registered provider.
// Optional ShellCommandOption values are forwarded to the final ExecuteShellCommand call.
//
//nolint:revive,cyclop,funlen,gocritic // Existing pipeline complexity; reporting adds only a deferred snapshot.
func (e *Executor) execute(info schema.ConfigAndStacksInfo, opts ...component.ExecutionOption) (resultErr error) {
	defer perf.Track(nil, "exec.ExecuteTerraform")()
	defer e.services.AttachComponentReporting(&resultErr, &info, "terraform", info.SubCommand)

	// Captured before any pipeline step can rewrite info.SubCommand (e.g.
	// handleDeploySubcommand rewrites "deploy" to "apply" in place so
	// downstream terraform invocation logic can treat them uniformly). The
	// exec-metadata record must report the command the user actually typed,
	// not its internal apply-equivalent rewrite.
	originalSubCommand := info.SubCommand

	log.Debug(
		"ExecuteTerraform entry",
		"SubCommand", info.SubCommand,
		"ComponentFromArg", info.ComponentFromArg,
		"FinalComponent", info.FinalComponent,
		"Stack", info.Stack,
		"StackFromArg", info.StackFromArg,
	)

	info.CliArgs = []string{"terraform", info.SubCommand, info.SubCommand2}
	planPolicy, err := loadTerraformPlanPolicy(&info)
	if err != nil {
		return err
	}

	atmosConfig, err := cfg.InitCliConfigWithContext(component.ContextFromOptions(opts...), info, true)
	if err != nil {
		return err
	}

	if info.NeedHelp {
		return nil
	}

	// Resolve the terraform executable (e.g. "terraform", "tofu", or a custom path).
	resolveTerraformCommand(&atmosConfig, &info)

	// Short-circuit for `terraform version` – no stack processing required.
	if info.SubCommand == "version" {
		return e.handleVersionSubcommand(&atmosConfig, &info, opts...)
	}

	// Test fixtures may start the emulator that authentication needs. Provision
	// their workdir and run their hooks first, retaining per-invocation source state.
	fixtureState, err := e.prepareTerraformTestFixtures(&atmosConfig, &info, opts...)
	if err != nil {
		return err
	}

	// Set up authentication (merge global + component auth, create AuthManager, inject bridge).
	authManager, err := e.setupTerraformAuth(&atmosConfig, &info)
	if err != nil {
		return err
	}

	// Process and validate stack configuration.
	shouldProcess, shouldCheckStack := shouldProcessStacks(&info)
	info, err = e.processExecutionStacks(&atmosConfig, &info, authManager)
	if err != nil {
		return err
	}

	// Stack processing rebuilds ComponentSection; keep the provisioning markers
	// so implicit init cannot re-copy the source over fixture-generated files.
	maps.Copy(info.ComponentSection, fixtureState)
	if shouldCheckStack && len(info.Stack) < 1 {
		return errUtils.ErrMissingStack
	}
	if !info.ComponentIsEnabled {
		log.Info("Component is not enabled and skipped", logFieldComponent, info.ComponentFromArg)
		return nil
	}
	planPolicy, err = bindTerraformPolicy(planPolicy, &info, atmosConfig.Templates.Settings.Delimiters...)
	if err != nil {
		return err
	}

	// Ensure ambient credential brokers (e.g., Atmos Pro github/sts) have provisioned before the
	// subprocess environment is built, so terraform's own `git::` module fetches can read private
	// repos via the inherited GIT_CONFIG_* rewrites. Process-once and gated (CI + configured).
	broker.EnsureCredentials(context.Background(), &atmosConfig)

	// Start the Terraform registry cache (no-op when disabled or caller-owned). The
	// ephemeral proxy must outlive the whole pipeline, so its Close is deferred here.
	// Env assembly merges its CLI-config contribution into the generated RC.
	cacheSetup, closeCache, err := startManagedTerraformCache(&atmosConfig, &info)
	if err != nil {
		return err
	}
	if cacheSetup != nil {
		defer closeCache()
	}

	// Remove the temporary Terraform CLI config (TF_CLI_CONFIG_FILE) after the whole
	// pipeline (init, workspace, plan/apply) completes. Registered before preparation,
	// which creates the file, so it is also removed when a later preparation step fails.
	defer cleanupTerraformRC(&info)

	// Executable mode runs the unit through the pinned terragrunt executable instead of native adaptation.
	if terragruntexec.Owns(&info) {
		if err := rejectTerragruntPlanPolicy(&info, planPolicy); err != nil {
			return err
		}
		// Test hooks already ran before authentication to bootstrap their fixtures.
		err := e.executeTerragruntUnit(component.ContextFromOptions(opts...), &atmosConfig, &info, terragruntUnitRun{shouldProcess: shouldProcess, runHooks: fixtureState == nil}, opts...)
		captureExecMetadataSync(&atmosConfig, originalSubCommand, &info, execMetadataSyncParams{
			Cmd:        component.InvokingCommandFromOptions(opts...),
			Parser:     component.MetadataParserFromOptions(opts...),
			Err:        err,
			Deferred:   component.DeferredExecMetadataFromOptions(opts...),
			MarkFailed: component.ExecMetadataFailureMarkerFromOptions(opts...),
		})
		return err
	}

	// Resolve paths, install toolchain, write varfiles, validate, run hooks, and build env.
	execCtx, err := e.prepareComponentExecution(component.ContextFromOptions(opts...), executionOutputWriters(opts...), &atmosConfig, &info, shouldProcess)
	if endedWithoutFailure(err) {
		return nil
	}
	if err != nil {
		return err
	}
	execCtx.planPolicy = planPolicy

	// Persist auth context so PostRunE hooks (e.g. store hooks that read
	// terraform outputs) can reuse the credentials established during this
	// execution. Without this, hooks create a fresh info with no auth.
	SetLastAuthContext(info.AuthContext, info.AuthManager)

	// Test hooks already ran before authentication to bootstrap their fixtures.
	if err := runRemainingTerraformHooks(&atmosConfig, &info, fixtureState == nil, opts...); err != nil {
		return err
	}

	// Run the full command pipeline: init, arg build, workspace, execute, cleanup.
	// Forward caller-provided options (e.g. CI stdout/stderr capture) alongside the environment option.
	opts = append(opts, component.WithEnvironment(info.SanitizedEnv))
	err = e.runPreparedPipeline(&atmosConfig, &info, execCtx, opts...)
	// A Terraform command can create, change, or remove state, and a failed apply can
	// still persist partial changes. Drop any preflight snapshot either way so a later
	// graph node (including one in a keep-going run) reads the current outputs.
	invalidateTerraformExecutionCaches(&info)

	captureExecMetadataSync(&atmosConfig, originalSubCommand, &info, execMetadataSyncParams{
		Cmd:        component.InvokingCommandFromOptions(opts...),
		Parser:     component.MetadataParserFromOptions(opts...),
		Err:        err,
		Deferred:   component.DeferredExecMetadataFromOptions(opts...),
		MarkFailed: component.ExecMetadataFailureMarkerFromOptions(opts...),
	})

	return err
}

// endedWithoutFailure reports whether preparation or the run ended the invocation without failing it:
// the component is excluded from the operation, or the errors policy ignored the failure.
func endedWithoutFailure(err error) bool {
	return errors.Is(err, errUtils.ErrComponentExcluded) || onlyRunIgnored(err)
}

// onlyRunIgnored reports whether err is an ignored failure and nothing else. A lifecycle hook that
// failed beside it, such as an init-from-module after hook, is an independent failure that still
// fails the command.
func onlyRunIgnored(err error) bool {
	return errors.Is(err, errUtils.ErrComponentRunIgnored) && !errors.Is(err, errUtils.ErrComponentHookFailed)
}

// invalidateTerraformExecutionCaches clears snapshots under both execution identities.
func invalidateTerraformExecutionCaches(info *schema.ConfigAndStacksInfo) {
	invalidateTerraformStateCache(info.Stack, info.ComponentFromArg)
	tfoutput.InvalidateComponentOutputs(info.Stack, info.ComponentFromArg)
	if info.StackFromArg != "" && info.StackFromArg != info.Stack {
		invalidateTerraformStateCache(info.StackFromArg, info.ComponentFromArg)
		tfoutput.InvalidateComponentOutputs(info.StackFromArg, info.ComponentFromArg)
	}
}

// captureExecMetadataSync reports an execution record to Atmos Pro for the
// synchronous allowlist (terraform plan/apply/deploy), blocking briefly per
// proexec.CaptureSync's own configurable timeout. No-op for every other
// terraform subcommand. SubCommand must be the subcommand the user actually
// invoked (captured before handleDeploySubcommand's in-place "deploy" ->
// "apply" rewrite), so a `deploy` invocation is reported as `deploy`, not
// misattributed to `apply`.
//
// Multi-component invocations (info.NodeHooks != nil, wired by
// cmd/terraform/utils.go's wirePerComponentHook for --affected/--all/query
// runs) are skipped here: this function fires once per graph node, but
// FR-006a requires exactly one execution record for the whole invocation.
// Cmd/terraform/utils.go's terraformNodeHooks accumulates each node's
// identity/outcome instead and fires a single aggregate CaptureSync call
// after the graph run completes (research.md Decisions 11/17).
//
// Structured plugin.TerraformOutputData enrichment described for User Story 3
// is obtained via parser, a closure supplied by cmd/terraform through
// WithExecMetadataParser (research.md Decision 18) — internal/exec never
// imports pkg/ci/plugins/terraform directly, since pkg/ci/internal/plugin is
// only importable from within the pkg/ci tree and, independently,
// pkg/ci/plugins/terraform itself imports internal/exec (a confirmed import
// cycle). Parser is nil for callers that don't wire one (e.g. tests), in
// which case data is reported as nil, same as before this data was wired.
// ExecMetadataSyncParams bundles the invoking Cobra command, the optional
// structured-output parser, and the command's own error — the three values
// captureExecMetadataSync needs beyond atmosConfig/subCommand/info, grouped
// to stay under the linter's argument-count limit.
type execMetadataSyncParams struct {
	Cmd    *cobra.Command
	Parser func(subCommand, component string, exitCode int, output string) any
	Err    error
	// Deferred, when set, holds the record for the caller to send once its after-hooks finish.
	Deferred *component.DeferredExecMetadata
	// MarkFailed classifies the parsed data as failed, keeping its raw exit code.
	MarkFailed func(data any)
}

func captureExecMetadataSync(atmosConfig *schema.AtmosConfiguration, subCommand string, info *schema.ConfigAndStacksInfo, params execMetadataSyncParams) {
	commandPath := "atmos terraform " + subCommand
	if !proexec.IsSyncCommand(commandPath) {
		return
	}

	if info.NodeHooks != nil {
		log.Debug("Skipping per-node exec-metadata sync capture: part of a multi-component run.", "component", info.ComponentFromArg)
		return
	}

	exitCode := errUtils.GetExitCode(params.Err)
	if params.Err != nil && exitCode == 0 {
		exitCode = 1
	}

	// FR-006e: TerraformExecData.exit_code must report the terraform/tofu subprocess's
	// real, pre-CI-remap exit code (info.ExecMetadataRawExitCode, set by
	// executeMainTerraformCommand), not the post-remap/neutralized exitCode above —
	// that value is reserved for the base envelope's own exit_code (FR-003), which
	// is unaffected by this. Falls back to exitCode when the raw field was never
	// populated (e.g. the pipeline failed before the main command ran at all, or a
	// test invokes captureExecMetadataSync directly without going through
	// executeMainTerraformCommand).
	rawExitCode := info.ExecMetadataRawExitCode
	if rawExitCode == 0 && exitCode != 0 {
		rawExitCode = exitCode
	}

	var args []string
	if info.ComponentFromArg != "" {
		args = []string{info.ComponentFromArg}
	}

	// Flags MUST be sourced from the invoking Cobra command's own record of
	// explicitly-set flags, not info.AdditionalArgsAndFlags — that field is a
	// pass-through-args collection that never contains atmos-recognized flags
	// like -s/--stack and has --upload-status stripped out of it before this
	// call runs, so it structurally cannot represent "the flags actually
	// passed" (research.md Decision 14).
	flags := proexec.FlagsFromCommand(params.Cmd)

	var data any
	if params.Parser != nil {
		// `apply -destroy` is a destroy, so the parser sees the effective command name and never
		// records it as an apply.
		command := execution.RecordedCommandName(subCommand, info.AdditionalArgsAndFlags)
		data = params.Parser(command, info.ComponentFromArg, rawExitCode, info.ExecMetadataRawOutput)
		// Exit 2 means "changes present" only for the detailed plan's own result. A prerequisite
		// or any other failure that merely exits 2 would classify as out_of_sync from the code
		// alone, so it is marked failed here, as the multi-component path does.
		if rawExitCode == detailedPlanChangesExitCode && !isDetailedPlanChangesResult(params.Err) && params.MarkFailed != nil {
			params.MarkFailed(data)
		}
		// A saved plan can describe a teardown, so a successful apply from it asserts no sync state.
		if proexec.AppliesSavedPlan(command, info) {
			proexec.WithholdStateOnSuccess(data)
		}
	}

	// info.ExecMetadataRawMetrics is typed `any` (not *process.ProcessMetrics)
	// to avoid an import cycle — pkg/metrics/process imports pkg/schema for
	// its own settings gate, so pkg/schema cannot import it back. A nil or
	// mistyped value here is silently treated as "no override", falling back
	// to proexec.buildRecord's own process.SelfUsageSoFar() default.
	metrics, _ := info.ExecMetadataRawMetrics.(*metricsprocess.ProcessMetrics)

	in := &proexec.ExecRecordInput{Command: "terraform " + subCommand, Args: args, Flags: flags, ExitCode: exitCode, Data: data, Metrics: metrics}
	send := func(postErr error) {
		// A failed required after-hook fails the operation without changing the raw exit code.
		if postErr != nil && params.MarkFailed != nil {
			params.MarkFailed(in.Data)
		}
		if syncErr := proexec.CaptureSync(atmosConfig, in); syncErr != nil {
			log.Debug("Exec-metadata sync capture returned an error.", "error", syncErr)
		}
	}
	if params.Deferred != nil {
		params.Deferred.Defer(send)
		return
	}
	send(nil)
}

// configurePluginCache returns environment variables for Terraform plugin caching.
// It checks if the user has already set TF_PLUGIN_CACHE_DIR (via OS env or global env),
// and if not, configures automatic caching based on atmosConfig.Components.Terraform.PluginCache.
func configurePluginCache(atmosConfig *schema.AtmosConfiguration) []string {
	override, overrideSet := pluginCacheOverride(atmosConfig)
	cache := tfplugin.Resolve(atmosConfig, override, overrideSet)
	if !cache.Automatic {
		if cache.Directory != "" {
			log.Debug("TF_PLUGIN_CACHE_DIR already set, skipping automatic plugin cache configuration")
		}
		return nil
	}
	return []string{
		fmt.Sprintf("%s=%s", terraformPluginCacheDirEnv, cache.Directory),
		fmt.Sprintf("%s=true", terraformPluginCacheMayBreakLockFileEnv),
	}
}

// pluginCacheOverride resolves explicit user configuration with the historical
// command-path precedence: process environment first, then atmos.yaml global env.
func pluginCacheOverride(atmosConfig *schema.AtmosConfiguration) (string, bool) {
	if value, ok := os.LookupEnv(terraformPluginCacheDirEnv); ok {
		return value, true
	}
	if atmosConfig != nil {
		value, ok := atmosConfig.Env[terraformPluginCacheDirEnv]
		return value, ok
	}
	return "", false
}

// disableTerraformPluginCacheForExecution removes Terraform/OpenTofu plugin-cache
// configuration from this execution. This is intentionally scoped to the current
// subprocess environment and config copy so concurrent graph runs can keep full
// scheduler parallelism without racing on a shared provider cache.
func disableTerraformPluginCacheForExecution(atmosConfig *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) {
	if atmosConfig == nil || info == nil {
		return
	}
	// Isolated stack lifecycle workers inherit the same cache policy as the
	// in-process Terraform scheduler, including during planfile verification.
	workerConfig := viper.New()
	_ = workerConfig.BindEnv(tfplugin.DisableCacheEnv, tfplugin.DisableCacheEnv)
	if workerConfig.GetString(tfplugin.DisableCacheEnv) == "true" {
		info.DisablePluginCache = true
	}
	if !info.DisablePluginCache {
		return
	}

	atmosConfig.Components.Terraform.PluginCache = false
	atmosConfig.Components.Terraform.PluginCacheDir = ""

	delete(atmosConfig.Env, terraformPluginCacheDirEnv)
	delete(atmosConfig.Env, terraformPluginCacheMayBreakLockFileEnv)
	delete(info.ComponentEnvSection, terraformPluginCacheDirEnv)
	delete(info.ComponentEnvSection, terraformPluginCacheMayBreakLockFileEnv)

	baseEnv := info.SanitizedEnv
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	info.SanitizedEnv = removeEnvKeys(baseEnv, terraformPluginCacheDirEnv, terraformPluginCacheMayBreakLockFileEnv)
	info.ComponentEnvList = removeEnvKeys(info.ComponentEnvList, terraformPluginCacheDirEnv, terraformPluginCacheMayBreakLockFileEnv)
}

func removeEnvKeys(env []string, keys ...string) []string {
	return removeEnvKeysForGOOS(env, runtime.GOOS, keys...)
}

// removeEnvKeysForGOOS keeps the Windows matching behavior testable on any host.
func removeEnvKeysForGOOS(env []string, goos string, keys ...string) []string {
	if len(env) == 0 || len(keys) == 0 {
		return env
	}
	skip := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		skip[key] = struct{}{}
	}

	// Allocate: callers may share the input slice (e.g. a reused SanitizedEnv),
	// and filtering in place would corrupt it for later or concurrent executions.
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		if shouldRemoveEnvKey(envKey(entry), skip, goos) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func shouldRemoveEnvKey(key string, skip map[string]struct{}, goos string) bool {
	if _, ok := skip[key]; ok {
		return true
	}
	if goos != "windows" {
		return false
	}
	_, skipCacheDir := skip[terraformPluginCacheDirEnv]
	_, skipCacheLockFile := skip[terraformPluginCacheMayBreakLockFileEnv]
	return (skipCacheDir && strings.EqualFold(key, terraformPluginCacheDirEnv)) ||
		(skipCacheLockFile && strings.EqualFold(key, terraformPluginCacheMayBreakLockFileEnv))
}

func envKey(entry string) string {
	for i := 0; i < len(entry); i++ {
		if entry[i] == '=' {
			return entry[:i]
		}
	}
	return entry
}

func runRemainingTerraformHooks(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, run bool, opts ...component.ExecutionOption) error {
	if !run {
		return nil
	}
	return runPreparedTerraformHooks(config, info, opts...)
}

func (e *Executor) processExecutionStacks(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, manager auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
	process, check := shouldProcessStacks(info)
	if !process {
		return *info, nil
	}
	return e.services.ProcessStacks(config, *info, check, info.ProcessTemplates, info.ProcessFunctions, info.Skip, manager)
}

// detailedPlanChangesExitCode is the exit code of `terraform plan -detailed-exitcode` when changes are present.
const detailedPlanChangesExitCode = 2

// isDetailedPlanChangesResult reports whether err leaves an exit code 2 as the detailed plan's own
// "changes present" result. The executor neutralizes that result to a nil error, so a nil error
// qualifies. Any other error, and any before-command prerequisite failure, is an ordinary failure
// that merely carries code 2.
func isDetailedPlanChangesResult(err error) bool {
	if err == nil {
		return true
	}
	var prerequisite *errUtils.PrerequisiteError
	return errUtils.IsDetailedPlanChanges(err) && !errors.As(err, &prerequisite)
}
