package output

//go:generate go run go.uber.org/mock/mockgen@latest -destination=mock_executor_test.go -package=output github.com/cloudposse/atmos/pkg/terraform/output TerraformRunner,WorkdirProvisioner,ComponentDescriber,StaticRemoteStateGetter,BackendGenerator

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/hashicorp/terraform-exec/tfexec"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/deferred"
	"github.com/cloudposse/atmos/pkg/dependencies"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/refcache"
)

// String constants for logging.
const (
	logKeyComponent = "component"
	logKeyStack     = "stack"
	logKeyWorkspace = "workspace"
	dotSeparator    = "."
	// MaxLogValueLen is the maximum length of a value to log before truncating.
	maxLogValueLen = 100
)

// TerraformRunner abstracts terraform-exec operations for testability.
type TerraformRunner interface {
	// Init runs terraform init with the given options.
	Init(ctx context.Context, opts ...tfexec.InitOption) error
	// WorkspaceNew creates a new terraform workspace.
	WorkspaceNew(ctx context.Context, workspace string, opts ...tfexec.WorkspaceNewCmdOption) error
	// WorkspaceSelect selects an existing terraform workspace.
	WorkspaceSelect(ctx context.Context, workspace string, opts ...tfexec.WorkspaceSelectOption) error
	// Output retrieves terraform outputs.
	Output(ctx context.Context, opts ...tfexec.OutputOption) (map[string]tfexec.OutputMeta, error)
	// SetStdout sets the stdout writer.
	SetStdout(w io.Writer)
	// SetStderr sets the stderr writer.
	SetStderr(w io.Writer)
	// SetEnv sets environment variables for terraform commands.
	SetEnv(env map[string]string) error
}

// RunnerFactory creates TerraformRunner instances.
type RunnerFactory func(workdir, executable string) (TerraformRunner, error)

// DescribeComponentParams contains parameters for describing a component.
type DescribeComponentParams struct {
	// SecretsMaskOnly preserves credential-free secret inspection for nested lookups.
	SecretsMaskOnly      bool
	AtmosConfig          *schema.AtmosConfiguration // Optional: Use provided config instead of initializing new one.
	Component            string
	Stack                string
	ProcessTemplates     bool
	ProcessYamlFunctions bool
	Skip                 []string
	AuthManager          any
}

// ComponentDescriber abstracts component description to break circular dependency with internal/exec.
type ComponentDescriber interface {
	// DescribeComponent returns the component configuration sections.
	DescribeComponent(params *DescribeComponentParams) (map[string]any, error)
}

// StaticRemoteStateGetter abstracts static remote state retrieval.
type StaticRemoteStateGetter interface {
	// GetStaticRemoteStateOutputs returns static remote state outputs if configured.
	GetStaticRemoteStateOutputs(sections *map[string]any) map[string]any
}

// OutputOptions configures behavior for terraform output retrieval.
type OutputOptions struct {
	// Skip propagates YAML function exclusions to the dependency component.
	Skip []string
	// SecretsMaskOnly preserves inspection mode in a separate output cache partition.
	SecretsMaskOnly bool
	// QuietMode suppresses terraform init/workspace output (sends to io.Discard).
	// Use this when formatting output for scripts to avoid polluting stdout/stderr.
	// If an error occurs, captured stderr is included in the error message.
	QuietMode bool
	// SkipInit skips terraform init, workspace select, and workspace cleanup.
	// Use this when the component was just applied and .terraform/ state is already correct.
	// Only terraform output is executed.
	SkipInit bool
}

// Executor orchestrates terraform output retrieval with dependency injection.
type Executor struct {
	runnerFactory           RunnerFactory
	componentDescriber      ComponentDescriber
	staticRemoteStateGetter StaticRemoteStateGetter
	workdirProvisioner      WorkdirProvisioner
	backendGenerator        BackendGenerator
	// initWithVars runs `terraform init` with TF_VAR_* in its environment when init.pass_vars is
	// enabled (see WithInitWithVars). Nil selects the os/exec default.
	initWithVars InitWithVarsFunc
}

// ExecutorOption configures the Executor.
type ExecutorOption func(*Executor)

// WithRunnerFactory sets a custom runner factory (for testing).
func WithRunnerFactory(factory RunnerFactory) ExecutorOption {
	defer perf.Track(nil, "output.WithRunnerFactory")()

	return func(e *Executor) {
		e.runnerFactory = factory
	}
}

// WithStaticRemoteStateGetter sets a custom static remote state getter.
func WithStaticRemoteStateGetter(getter StaticRemoteStateGetter) ExecutorOption {
	defer perf.Track(nil, "output.WithStaticRemoteStateGetter")()

	return func(e *Executor) {
		e.staticRemoteStateGetter = getter
	}
}

// WithWorkdirProvisioner sets a custom workdir provisioner (for testing).
func WithWorkdirProvisioner(p WorkdirProvisioner) ExecutorOption {
	defer perf.Track(nil, "output.WithWorkdirProvisioner")()

	return func(e *Executor) {
		e.workdirProvisioner = p
	}
}

// WithBackendGenerator overrides the BackendGenerator used by execute() when it
// regenerates backend.tf.json and providers_override.tf.json. The default is
// &defaultBackendGenerator{}; this option is primarily an internal test seam
// that lets unit tests assert whether regeneration was invoked (see the #2356
// regression tests). BackendGenerator is not a stable external extension point.
func WithBackendGenerator(g BackendGenerator) ExecutorOption {
	defer perf.Track(nil, "output.WithBackendGenerator")()

	return func(e *Executor) {
		e.backendGenerator = g
	}
}

// NewExecutor creates an Executor with the required ComponentDescriber and optional configurations.
func NewExecutor(describer ComponentDescriber, opts ...ExecutorOption) *Executor {
	defer perf.Track(nil, "output.NewExecutor")()

	e := &Executor{
		runnerFactory:      defaultRunnerFactory,
		componentDescriber: describer,
		workdirProvisioner: &defaultWorkdirProvisioner{},
		backendGenerator:   &defaultBackendGenerator{},
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// GetAllOutputs retrieves all terraform outputs for a component in a stack.
// This is used by the --format flag to get all outputs at once for formatting.
func (e *Executor) GetAllOutputs(
	atmosConfig *schema.AtmosConfiguration,
	component string,
	stack string,
	skipInit bool,
	authContext *schema.AuthContext,
	authManager any,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "output.Executor.GetAllOutputs")()

	// Use quiet mode to suppress terraform init/workspace output.
	opts := &OutputOptions{QuietMode: true, SkipInit: skipInit}
	key := refcache.NewKey(atmosConfig, stack, component)
	scopeOutputKey(&key, authContext, authManager, opts)
	if outputs := checkOutputsCache(&key, component, stack); outputs != nil {
		return outputs, nil
	}

	message := fmt.Sprintf("Fetching all outputs from %s in %s", component, stack)
	stopSpinner := startSpinnerOrLog(atmosConfig, message, component, stack)
	defer stopSpinner()

	outputs, err := e.fetchAndCacheOutputs(atmosConfig, component, stack, &key, authContext, opts, authManager)
	if err != nil {
		outputLookupFailed(message)
		return nil, err
	}

	outputLookupSucceeded(message)
	return outputs, nil
}

// GetOutput retrieves a specific terraform output for a component in a stack.
//
//nolint:revive,funlen // argument-limit: matches GetTerraformOutput signature for backward compatibility.
func (e *Executor) GetOutput(
	atmosConfig *schema.AtmosConfiguration,
	stack string,
	component string,
	output string,
	skipCache bool,
	authContext *schema.AuthContext,
	authManager any,
) (any, bool, error) {
	defer perf.Track(atmosConfig, "output.Executor.GetOutput")()

	// Validate authManager type if provided.
	if authManager != nil {
		if _, ok := authManager.(auth.AuthManager); !ok {
			return nil, false, fmt.Errorf("%w: expected auth.AuthManager", errUtils.ErrInvalidAuthManagerType)
		}
	}

	key := refcache.NewKey(atmosConfig, stack, component)
	scopeOutputKey(&key, authContext, authManager, nil)

	// Check cache first.
	if !skipCache {
		if result := resolveOutputFromCache(atmosConfig, &key, component, stack, output); result != nil {
			return result.value, result.exists, result.err
		}
	}

	message := fetchingOutputMessage(output, component, stack)
	stopSpinner := startSpinnerOrLog(atmosConfig, message, component, stack)
	defer stopSpinner()

	// Describe the component to get its configuration.
	sections, err := e.componentDescriber.DescribeComponent(&DescribeComponentParams{
		AtmosConfig:          atmosConfig,
		Component:            component,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		AuthManager:          authManager,
	})
	if err != nil {
		outputLookupFailed(message)
		return nil, false, wrapDescribeError(component, stack, err)
	}

	// Check for static remote state backend.
	if e.staticRemoteStateGetter != nil {
		if staticOutputs := e.staticRemoteStateGetter.GetStaticRemoteStateOutputs(&sections); staticOutputs != nil {
			terraformOutputsCache.Store(key, staticOutputs)
			value, exists, resultErr := GetStaticRemoteStateOutput(atmosConfig, component, stack, staticOutputs, output)
			if resultErr != nil {
				outputLookupFailed(message)
				return nil, false, resultErr
			}
			outputLookupSucceeded(message)
			return value, exists, nil
		}
	}

	// Execute terraform output.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*5)
	defer cancel()

	outputs, err := e.execute(ctx, atmosConfig, component, stack, sections, authContext, nil, true, authManager)
	if err != nil {
		outputLookupFailed(message)
		return nil, false, errUtils.Build(errUtils.ErrTerraformOutputFailed).
			WithCause(err).
			WithExplanationf("failed to execute terraform output for component %s in stack %s", component, stack).
			Err()
	}

	// Cache the result.
	terraformOutputsCache.Store(key, outputs)

	value, exists, resultErr := getOutputVariable(atmosConfig, component, stack, outputs, output)
	if resultErr != nil {
		outputLookupFailed(message)
		return nil, false, resultErr
	}

	outputLookupSucceeded(message)
	return value, exists, nil
}

// GetOutputWithOptions retrieves a specific terraform output with explicit execution options.
// Unlike GetOutput, this method accepts OutputOptions so callers can pass SkipInit: true
// when the workdir is already initialised (e.g. after-terraform-apply hooks).
//
//nolint:revive // argument-limit: matches GetOutput signature plus opts.
func (e *Executor) GetOutputWithOptions(
	atmosConfig *schema.AtmosConfiguration,
	stack string,
	component string,
	output string,
	skipCache bool,
	authContext *schema.AuthContext,
	authManager any,
	opts *OutputOptions,
) (any, bool, error) {
	defer perf.Track(atmosConfig, "output.Executor.GetOutputWithOptions")()

	// Validate authManager type if provided.
	if authManager != nil {
		if _, ok := authManager.(auth.AuthManager); !ok {
			return nil, false, fmt.Errorf("%w: expected auth.AuthManager", errUtils.ErrInvalidAuthManagerType)
		}
	}

	maskOnly := opts != nil && opts.SecretsMaskOnly
	key := refcache.NewKey(atmosConfig, stack, component)
	scopeOutputKey(&key, authContext, authManager, opts)

	// Check cache first.
	if !skipCache {
		if result := resolveOutputFromCache(atmosConfig, &key, component, stack, output); result != nil {
			return result.value, result.exists, result.err
		}
	}

	message := fetchingOutputMessage(output, component, stack)
	stopSpinner := startSpinnerOrLog(atmosConfig, message, component, stack)
	defer stopSpinner()

	// Describe the component to get its configuration.
	sections, yamlFunctions, err := e.describeOutputWithOptions(atmosConfig, component, stack, authManager, opts)
	if err != nil {
		outputLookupFailed(message)
		return nil, false, wrapDescribeError(component, stack, err)
	}

	// Check for static remote state backend.
	if staticOutputs := e.staticOutputValues(&sections); staticOutputs != nil {
		cacheOutputValues(&key, staticOutputs, maskOnly)
		value, exists, resultErr := GetStaticRemoteStateOutput(atmosConfig, component, stack, staticOutputs, output)
		return completeOutputLookup(message, value, exists, resultErr)
	}

	// Execute terraform output with caller-supplied options.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*5)
	defer cancel()

	outputs, err := e.execute(ctx, atmosConfig, component, stack, sections, authContext, opts, yamlFunctions, authManager)
	if err != nil {
		outputLookupFailed(message)
		return nil, false, errUtils.Build(errUtils.ErrTerraformOutputFailed).
			WithCause(err).
			WithExplanationf("failed to execute terraform output for component %s in stack %s", component, stack).
			Err()
	}

	// Cache the result.
	cacheOutputValues(&key, outputs, maskOnly)

	value, exists, resultErr := getOutputVariable(atmosConfig, component, stack, outputs, output)
	return completeOutputLookup(message, value, exists, resultErr)
}

// ExecuteWithSections retrieves terraform outputs using pre-loaded sections.
// This is used when the caller already has sections from ExecuteDescribeComponent.
//
// Caller contract: the sections MUST have been produced by a DescribeComponent
// call with ProcessYamlFunctions=true — i.e. any !terraform.state / !terraform.output /
// other YAML-function tags in the stack config have already been evaluated into
// concrete values. Internally this calls execute() with processYamlFunctions=true,
// which will regenerate backend.tf.json and providers_override.tf.json from the
// sections. Passing sections with literal "!terraform.state ..." strings would
// cause the exact corruption that issue #2356 guards against downstream.
func (e *Executor) ExecuteWithSections(
	atmosConfig *schema.AtmosConfiguration,
	component, stack string,
	sections map[string]any,
	authContext *schema.AuthContext,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "output.Executor.ExecuteWithSections")()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*5)
	defer cancel()

	return e.execute(ctx, atmosConfig, component, stack, sections, authContext, nil, true)
}

// fetchAndCacheOutputs retrieves outputs and stores them in cache.
//
//nolint:revive // argument-limit: internal function with complex state.
func (e *Executor) fetchAndCacheOutputs(
	atmosConfig *schema.AtmosConfiguration,
	component, stack string,
	key *refcache.Key,
	authContext *schema.AuthContext,
	opts *OutputOptions,
	authManager any,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "output.Executor.fetchAndCacheOutputs")()

	yamlFunctions := processYamlFunctions(opts, authManager)
	sections, err := e.componentDescriber.DescribeComponent(&DescribeComponentParams{
		AtmosConfig:          atmosConfig,
		Component:            component,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: yamlFunctions,
		AuthManager:          authManager,
	})
	if err != nil {
		return nil, wrapDescribeError(component, stack, err)
	}

	// Check for static remote state backend.
	if e.staticRemoteStateGetter != nil {
		if staticOutputs := e.staticRemoteStateGetter.GetStaticRemoteStateOutputs(&sections); staticOutputs != nil {
			terraformOutputsCache.Store(*key, staticOutputs)
			return staticOutputs, nil
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*5)
	defer cancel()

	outputs, err := e.execute(ctx, atmosConfig, component, stack, sections, authContext, opts, yamlFunctions, authManager)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrTerraformOutputFailed).
			WithCause(err).
			WithExplanationf("failed to execute terraform output for component %s in stack %s", component, stack).
			Err()
	}

	terraformOutputsCache.Store(*key, outputs)
	return outputs, nil
}

// execute retrieves terraform outputs for a component.
// This is the core execution logic that orchestrates all the terraform output retrieval steps.
//
//nolint:revive,funlen // argument-limit: internal function with complex state.
func (e *Executor) execute(
	ctx context.Context,
	atmosConfig *schema.AtmosConfiguration,
	component, stack string,
	sections map[string]any,
	authContext *schema.AuthContext,
	opts *OutputOptions,
	processYamlFunctions bool,
	authManagers ...any,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "output.Executor.execute")()

	// Step 1: Check if component should be processed.
	enabled, abstract := IsComponentProcessable(sections)
	if !enabled || abstract {
		return handleDisabledComponent(component, stack, enabled, abstract), nil
	}

	request := &ConfigurationStateRequest{Sections: sections, Component: component, Stack: stack, AuthContext: authContext, AuthManagers: authManagers}
	resolved, err := prepareOutputConfiguration(ctx, atmosConfig, request, opts != nil && opts.SkipInit)
	if err != nil {
		return nil, err
	}
	config, skipInit := resolved.config, resolved.skipInit
	defer resolved.cleanup()
	if resolved.owned {
		processYamlFunctions = !skipInit
	}

	// Step 2.5: Auto-provision JIT workdir if needed before toolchain resolution and init.
	// Must run first so the workdir directory exists when backend files are written into it.
	if err := e.ensureWorkdirProvisioned(ctx, atmosConfig, sections, authContext, component, stack, config); err != nil {
		return nil, err
	}

	// Step 3: Resolve toolchain dependencies and executable path.
	// This ensures that toolchain-installed executables (e.g., tofu via `atmos toolchain install`)
	// are found even when they are not on the system PATH. Without this, template functions like
	// atmos.Component() and YAML functions like !terraform.output fail with "executable not found".
	tenv, err := dependencies.ForSections(atmosConfig, sections)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve toolchain for %s in %s: %w", component, stack, err)
	}
	config.Executable = tenv.Resolve(config.Executable)

	// Steps 4 and 5: regenerate backend.tf.json and providers_override.tf.json.
	//
	// Why execute() regenerates these at all: this function is also the entry
	// point for callers that never ran init/apply in this process — static
	// remote state lookups, cross-stack !terraform.output evaluation, and the
	// auth-present `atmos terraform output` path. Those callers need the
	// artifacts on disk so the subsequent `tofu output` call can read state.
	//
	// Why it's guarded: when YAML functions were skipped upstream (e.g. an
	// after-* hook with SkipInit=true and no authManager; see #2356),
	// config.Backend and config.Providers still contain literal
	// "!terraform.state ..." strings. Writing those to disk would corrupt the
	// correctly-rendered file produced by the preceding init/apply phase.
	// Skipping regen is safe in that path because init/apply just ran in this
	// process and has already written valid artifacts.
	if err := e.generateOutputFiles(config, request, processYamlFunctions); err != nil {
		return nil, err
	}

	// Step 6: Create terraform runner.
	runner, err := e.runnerFactory(config.ComponentPath, config.Executable)
	if err != nil {
		return nil, err
	}

	// Step 7: Configure quiet mode if requested.
	stderrCapture := configureOutputCapture(runner, opts)

	// Step 8: Setup environment variables.
	envSetup := &defaultEnvironmentSetup{}
	environMap, err := envSetup.SetupEnvironment(config, authContext)
	if err != nil {
		return nil, err
	}
	pluginCache := configurePluginCache(atmosConfig, config, environMap)
	// Prepend toolchain bin dirs to subprocess PATH so terraform/tofu subprocesses
	// can also find toolchain-installed binaries. Uses PrependToPath to preserve
	// any PATH overrides from the component's env section.
	if err := prependOutputToolchainPath(tenv, environMap); err != nil {
		return nil, err
	}
	// terraform-exec rejects TF_VAR_* in SetEnv (issue #3231), so the runner gets a TF_VAR-free copy;
	// the full environMap (with TF_VAR_* from init.pass_vars, issue #1412) is delivered to the init
	// subprocess by the runner returned from withVarsInit, and still feeds the smart-init fingerprint.
	if err := setRunnerEnv(runner, environMap); err != nil {
		return nil, err
	}
	runner = e.withVarsInit(runner, config, environMap, stderrCapture)
	runner, err = withRetryPolicies(runner, &schema.ConfigAndStacksInfo{ComponentFromArg: component, Stack: stack, ComponentSection: sections}, stderrCapture)
	if err != nil {
		return nil, err
	}

	// Steps 9-10: Decide whether terraform init needs to run at all ("smart
	// init" — see pkg/terraform/autoinit), run it with the right flags when it
	// does, and ensure the workspace is selected. Skipped entirely when
	// SkipInit is set: the component was just applied and .terraform/ state is
	// already correct — re-initializing would require auth credentials that
	// may not be available in PostRunE context.
	if err := e.ensureInitialized(ctx, atmosConfig, runner, config, component, stack, stderrCapture, pluginCache, environMap, skipInit); err != nil {
		return nil, err
	}

	// Step 11: Execute terraform output, recovering automatically if
	// terraform/tofu reports afterward that init was in fact required.
	outputMeta, err := e.runOutputWithInitRecovery(ctx, atmosConfig, runner, config, component, stack, stderrCapture, pluginCache, environMap, skipInit)
	if err != nil {
		return nil, err
	}

	// Step 12: Process and convert output values.
	return processOutputs(outputMeta, atmosConfig), nil
}

// generateOutputFiles leaves retained skip-init files exactly as their prior execution wrote them.
func (e *Executor) generateOutputFiles(config *ComponentConfig, request *ConfigurationStateRequest, enabled bool) error {
	if !enabled {
		log.Debug("Skipping backend/providers regeneration: YAML functions were not processed upstream (see #2356)", "component", request.Component, "stack", request.Stack)
		return nil
	}
	if err := e.backendGenerator.GenerateBackendIfNeeded(config, request.Component, request.Stack, request.AuthContext); err != nil {
		return err
	}
	return e.backendGenerator.GenerateProvidersIfNeeded(config, request.AuthContext)
}

func configureOutputCapture(runner TerraformRunner, opts *OutputOptions) *quietModeWriter {
	if opts == nil || !opts.QuietMode {
		return nil
	}
	runner.SetStdout(io.Discard)
	capture := newQuietModeWriter()
	runner.SetStderr(capture)
	return capture
}

func prependOutputToolchainPath(tenv *dependencies.ToolchainEnvironment, environment map[string]string) error {
	base := environment["PATH"]
	path, err := tenv.RebasePath(base)
	if err == nil && path != base {
		environment["PATH"] = path
	}
	return err
}

// staticOutputValues keeps missing static-state support distinct from an empty static result.
func (e *Executor) staticOutputValues(sections *map[string]any) map[string]any {
	if e.staticRemoteStateGetter == nil {
		return nil
	}
	return e.staticRemoteStateGetter.GetStaticRemoteStateOutputs(sections)
}

// cacheOutputValues never caches deferred secrets during a mask-only lookup.
func cacheOutputValues(key *refcache.Key, outputs map[string]any, maskOnly bool) {
	if !maskOnly || deferred.IsCacheable(outputs) {
		terraformOutputsCache.Store(*key, outputs)
	}
}

// describeOutputWithOptions preserves mask-only evaluation and auth context routing.
func (e *Executor) describeOutputWithOptions(atmosConfig *schema.AtmosConfiguration, component, stack string, authManager any, opts *OutputOptions) (map[string]any, bool, error) {
	yamlFunctions := processYamlFunctions(opts, authManager)
	sections, err := e.componentDescriber.DescribeComponent(&DescribeComponentParams{
		SecretsMaskOnly:      opts != nil && opts.SecretsMaskOnly,
		Skip:                 optsSkip(opts),
		AtmosConfig:          atmosConfig,
		Component:            component,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: yamlFunctions,
		AuthManager:          authManager,
	})
	return sections, yamlFunctions, err
}

// completeOutputLookup keeps success and error reporting after output selection.
func completeOutputLookup(message string, value any, exists bool, err error) (any, bool, error) {
	if err != nil {
		outputLookupFailed(message)
		return nil, false, err
	}
	outputLookupSucceeded(message)
	return value, exists, nil
}
