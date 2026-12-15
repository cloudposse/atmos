package hooks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// stepIdentityAuth is the part of the Atmos Auth manager a hook step needs to run as an
// identity. It is an interface so tests can supply a generated mock manager.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_step_identity_test.go -package=hooks
type stepIdentityAuth interface {
	GetCachedCredentials(ctx context.Context, identityName string) (*types.WhoamiInfo, error)
	Authenticate(ctx context.Context, identityName string) (*types.WhoamiInfo, error)
	PrepareShellEnvironment(ctx context.Context, identityName string, currentEnv []string) ([]string, error)
	withCredentialLaunch(ctx context.Context, identity string) context.Context
}

type hookIdentityManager struct {
	types.AuthManager
}

func (m hookIdentityManager) withCredentialLaunch(ctx context.Context, identity string) context.Context {
	return auth.WithCredentialLaunch(ctx, m.AuthManager, identity)
}

// newStepIdentityAuth builds the auth manager for a hook step from the auth configuration
// that applies to the hook. Tests replace it.
var newStepIdentityAuth = func(ctx *ExecContext, authConfig *schema.AuthConfig) (stepIdentityAuth, error) {
	cliConfigPath := ""
	if ctx.AtmosConfig != nil {
		cliConfigPath = ctx.AtmosConfig.CliConfigPath
	}
	// The manager gets its own stack info, not ctx.Info: authenticating a step identity must
	// never replace the auth context of the component operation this hook runs around.
	stackInfo := &schema.ConfigAndStacksInfo{AuthContext: &schema.AuthContext{}}
	manager, err := auth.NewAuthManager(authConfig, credentials.NewCredentialStoreWithConfig(authConfig), validation.NewValidator(), stackInfo, cliConfigPath)
	if err != nil {
		return nil, err
	}
	return hookIdentityManager{AuthManager: manager}, nil
}

// Log keys shared by the hook step identity messages.
const (
	logKeyHook     = "hook"
	logKeyStep     = "step"
	logKeyIdentity = "identity"
)

// applyStepIdentity runs a hook step as an Atmos Auth identity, matching the step-level
// `identity:` field of workflows and custom commands. It replaces the subprocess environment
// in vars with the identity's environment (cloud credentials plus any registry or cluster
// integration, for example the DOCKER_CONFIG an `aws/ecr` integration writes) and returns a
// launch context and a function that restores the previous environment once the step has finished.
//
// A step that sets `identity:` uses that identity, and a failure to authenticate fails the
// step. A step that sets none inherits the identity of the component the hook belongs to, but
// only when that identity already holds valid cached credentials. The component operation
// authenticates before most hooks run, so its steps inherit silently; a hook that runs before
// authentication (for example one that starts the emulator the identity needs) is not made to
// authenticate, and never prompts.
//
// Authentication is bound to runCtx, so the deadline of a step `timeout:` also ends a pending
// identity authorization.
func applyStepIdentity(runCtx context.Context, ctx *ExecContext, vars *runnerstep.Variables, step *schema.WorkflowStep) (context.Context, func(), error) {
	defer perf.Track(nil, "hooks.applyStepIdentity")()

	noop := func() {}
	if ctx == nil || step == nil || vars == nil {
		return runCtx, noop, nil
	}
	if ctx.Info != nil && ctx.Info.Identity == cfg.IdentityFlagDisabledValue {
		log.Debug("Authentication is disabled, running hook step without an identity", logKeyHook, ctx.HookName, logKeyStep, step.Name)
		return runCtx, noop, nil
	}
	authConfig, err := componentAuthConfig(ctx)
	if err != nil {
		return runCtx, noop, err
	}
	selected := selectStepIdentity(ctx, step, authConfig)
	if selected.name == "" {
		return runCtx, noop, nil
	}
	launchCtx, env, err := selected.environment(runCtx, ctx, &stepIdentityRequest{step: step, authConfig: authConfig, baseEnv: vars.EnvSlice()})
	if err != nil {
		return runCtx, noop, err
	}
	if env == nil {
		return runCtx, noop, nil
	}
	log.Debug("Prepared hook step environment with identity", logKeyHook, ctx.HookName, logKeyStep, step.Name, logKeyIdentity, selected.name, "inherited", !selected.explicit)
	return launchCtx, vars.ScopeProcessEnv(env), nil
}

// stepIdentity is the identity a hook step runs as. An explicit identity comes from the step's
// own `identity:` field; any other is inherited from the component.
type stepIdentity struct {
	name     string
	explicit bool
}

// selectStepIdentity picks the step's own identity, falling back to the component's.
func selectStepIdentity(ctx *ExecContext, step *schema.WorkflowStep, authConfig *schema.AuthConfig) stepIdentity {
	if explicit := strings.TrimSpace(step.Identity); explicit != "" {
		return stepIdentity{name: explicit, explicit: true}
	}
	return stepIdentity{name: componentIdentity(ctx, authConfig)}
}

// stepIdentityRequest groups what preparing an identity environment needs, so environment
// stays within the project's per-function argument limit.
type stepIdentityRequest struct {
	step       *schema.WorkflowStep
	authConfig *schema.AuthConfig
	baseEnv    []string
}

// environment prepares the subprocess environment and its launch context. An unavailable
// inherited identity leaves the context unchanged and supplies no environment.
func (s stepIdentity) environment(runCtx context.Context, ctx *ExecContext, req *stepIdentityRequest) (context.Context, []string, error) {
	step := req.step
	manager, err := newStepIdentityAuth(ctx, req.authConfig)
	if err != nil {
		if !s.explicit {
			log.Debug("Cannot build an auth manager for the component identity, running hook step without it", logKeyHook, ctx.HookName, logKeyStep, step.Name, "error", err)
			return runCtx, nil, nil
		}
		return runCtx, nil, fmt.Errorf("%w: hook %q step %q identity %q: %w", errUtils.ErrAuthManager, ctx.HookName, step.Name, s.name, err)
	}
	env, err := s.prepare(runCtx, manager, req.baseEnv)
	if err != nil {
		return runCtx, nil, errUtils.WrapAuthenticationFailed(errUtils.WrapAuthenticationFailed(err, "identity %q", s.name), "hook %q step %q", ctx.HookName, step.Name)
	}
	if env == nil {
		return runCtx, nil, nil
	}
	return manager.withCredentialLaunch(runCtx, s.name), env, nil
}

// prepare authenticates when needed and builds the identity environment. An inherited identity
// never authenticates: without valid cached credentials it yields no environment. Every auth
// call receives runCtx, so a step deadline ends an authorization that is still waiting.
func (s stepIdentity) prepare(runCtx context.Context, manager stepIdentityAuth, baseEnv []string) ([]string, error) {
	if _, err := manager.GetCachedCredentials(runCtx, s.name); err != nil {
		if isHookIdentityPolicyFailure(err) {
			return nil, err
		}
		if !s.explicit {
			log.Debug("Component identity has no valid cached credentials, running hook step without it", logKeyIdentity, s.name, "error", err)
			return nil, nil
		}
		if err := authenticateStepIdentity(runCtx, manager, s.name); err != nil {
			return nil, err
		}
	}
	env, err := manager.PrepareShellEnvironment(runCtx, s.name, baseEnv)
	if err != nil && !s.explicit && !isHookIdentityPolicyFailure(err) {
		log.Debug("Cannot prepare the component identity environment, running hook step without it", logKeyIdentity, s.name, "error", err)
		return nil, nil
	}
	return env, err
}

func isHookIdentityPolicyFailure(err error) bool {
	return guard.IsCredentialPolicyFailure(err) || errors.Is(err, errUtils.ErrPolicyDenied)
}

// authenticateStepIdentity performs a full authentication, keeping a user cancellation clean.
func authenticateStepIdentity(ctx context.Context, manager stepIdentityAuth, identity string) error {
	_, err := manager.Authenticate(ctx, identity)
	if errors.Is(err, errUtils.ErrUserAborted) {
		return errUtils.ErrUserAborted
	}
	return err
}

// componentAuthConfig returns the auth configuration that applies to the hook: the auth
// section of the component the hook belongs to, or the project's global auth configuration for
// a hook with no component auth section (for example a repository-level operation hook), so an
// identity declared in `atmos.yaml` resolves there too.
func componentAuthConfig(ctx *ExecContext) (*schema.AuthConfig, error) {
	if ctx.Info == nil || len(ctx.Info.ComponentAuthSection) == 0 {
		return globalAuthConfig(ctx), nil
	}
	var authConfig schema.AuthConfig
	if err := mapstructure.Decode(ctx.Info.ComponentAuthSection, &authConfig); err != nil {
		return nil, fmt.Errorf("%w: failed to decode component auth config for hook %q: %w", errUtils.ErrInvalidAuthConfig, ctx.HookName, err)
	}
	// The edition pin is lost in the map form of the auth section.
	auth.RestoreComponentAuthMetadata(&authConfig, ctx.AtmosConfig)
	return &authConfig, nil
}

// globalAuthConfig returns a copy of the project's global auth configuration, or an empty one
// when there is no project configuration.
func globalAuthConfig(ctx *ExecContext) *schema.AuthConfig {
	if ctx.AtmosConfig == nil {
		return &schema.AuthConfig{}
	}
	authConfig := auth.CopyGlobalAuthConfig(&ctx.AtmosConfig.Auth)
	auth.RestoreComponentAuthMetadata(authConfig, ctx.AtmosConfig)
	return authConfig
}

// componentIdentity names the identity the component operation runs as: the one selected on
// the command line, otherwise the single identity marked `default: true`. It never prompts, so
// a component with no default identity, or with several, yields none.
func componentIdentity(ctx *ExecContext, authConfig *schema.AuthConfig) string {
	if ctx.Info != nil {
		if selected := strings.TrimSpace(ctx.Info.Identity); selected != "" {
			return selected
		}
	}
	if authConfig == nil {
		return ""
	}
	found := ""
	for name := range authConfig.Identities {
		if !authConfig.Identities[name].Default {
			continue
		}
		if found != "" {
			return ""
		}
		found = name
	}
	return found
}

// hookStepRun groups what running one hook step needs, so runHookStep stays within the
// project's per-function argument limit.
type hookStepRun struct {
	// runCtx carries the step's cancellation and `timeout:` deadline into authentication.
	runCtx context.Context
	ctx    *ExecContext
	vars   *runnerstep.Variables
	policy hookStepPolicy
	step   *schema.WorkflowStep
	index  int
}

// declaresImages reports whether the step's freshness depends on a registry lookup.
func declaresImages(step *schema.WorkflowStep) bool {
	return step.Artifacts != nil && len(step.Artifacts.Images) > 0
}

// needsRegistry reports whether the step's `when:` decision probes a registry: the step declares
// `artifacts.images` and its effective condition references a fact the image check feeds. A
// condition that replaces the check, such as `never`, needs no registry credentials.
func (r *hookStepRun) needsRegistry() bool {
	if !declaresImages(r.step) {
		return false
	}
	declared := freshness.StepDeclarations{Inputs: r.step.Inputs, Artifacts: r.step.Artifacts, Preconditions: r.step.Preconditions}
	return freshness.NeedsArtifactFacts(freshness.EffectiveWhen(r.step.When, declared))
}

// applyIdentity applies the step's identity and records how to undo it.
func (r *hookStepRun) applyIdentity(restore *func()) error {
	runCtx := r.runCtx
	if runCtx == nil {
		runCtx = context.Background()
	}
	launchCtx, applied, err := applyStepIdentity(runCtx, r.ctx, r.vars, r.step)
	if err != nil {
		return err
	}
	r.runCtx = launchCtx
	*restore = applied
	return nil
}

// applyLateIdentity applies the step's identity after the `when:` decision, for a step that did
// not need it earlier. A dry run applies none: a native preview executes nothing against the
// cloud, so it needs no credentials and must not authenticate to show what would happen.
func (r *hookStepRun) applyLateIdentity(restore *func(), early bool) error {
	if early || r.ctx.DryRun {
		return nil
	}
	return r.applyIdentity(restore)
}

// probeEnv returns the environment the registry probe of `artifacts.images` resolves credentials
// from. It is the environment the step subprocess receives: the variables environment (which
// holds the identity environment when one is applied) overlaid with the step's own `env:`, which
// wins, resolved exactly as the step executor resolves it (templates rendered, `!literal` entries
// kept as written). A step whose decision probes no registry, or that sets no `env:`, uses the
// variables environment.
func (r *hookStepRun) probeEnv() (map[string]string, error) {
	if !r.needsRegistry() || len(r.step.Env) == 0 {
		return r.vars.Env, nil
	}
	resolved, err := r.vars.ResolveStepEnvMap(r.step, r.step.Env)
	if err != nil {
		return nil, fmt.Errorf("hook %q step %q: %w", r.ctx.HookName, r.step.Name, err)
	}
	env := make(map[string]string, len(r.vars.Env))
	maps.Copy(env, r.vars.Env)
	maps.Copy(env, resolved)
	return env, nil
}

// shouldRun evaluates the step's `when:` decision with the environment its registry probe uses.
func (r *hookStepRun) shouldRun() (bool, error) {
	env, err := r.probeEnv()
	if err != nil {
		return false, err
	}
	return r.policy.shouldRun(r.runCtx, r.ctx, r.step, r.index, env)
}

// skipsForDryRun reports whether the step must not run because the component operation is a dry
// run and the step's type has no dry-run mode of its own. It tells the user the step would have run.
func (r *hookStepRun) skipsForDryRun() bool {
	if !r.ctx.DryRun || stepPreviewsNatively(r.step.Type) {
		return false
	}
	ui.Info(dryRunSkipMessage(r.step))
	return true
}

// logSkipped reports a step that did not run because its `when:` condition did not match. A step
// that declares `artifacts.images` is skipped because its images already exist, which the user
// sees; any other skip is only logged.
func (r *hookStepRun) logSkipped() {
	if message := skippedImagesMessage(r.step); message != "" {
		ui.Info(message)
	}
	log.Debug("Skipping hook step, `when` condition did not match", logKeyHook, r.ctx.HookName, logKeyStep, r.step.Name)
}

// recordSuccess persists the step's freshness state. A dry run executes nothing, so it records nothing.
func (r *hookStepRun) recordSuccess() {
	if r.ctx.DryRun {
		return
	}
	r.policy.recordSuccess(r.step, r.index)
}

// runHookStep decides whether a hook step runs, runs it as its identity, and records its
// freshness state. It returns a nil result when the step is skipped.
//
// The identity is applied before the `when:` decision only when that decision needs registry
// credentials (the step declares `artifacts.images` and its effective condition uses the image
// check). Otherwise it is applied after, so a step that is skipped never authenticates. A dry run applies it only early: a step that previews
// natively needs no credentials, so it never authenticates just to show what would run.
//
// Under a dry run the `when:` decision still runs, so a step that would be skipped is reported
// as skipped. A step that would run executes in its own dry-run mode, or is reported and not
// executed when its type has none; neither records freshness state.
func runHookStep(run *hookStepRun, execute func(context.Context) (*runnerstep.StepResult, error)) (*runnerstep.StepResult, error) {
	restore := func() {}
	defer func() { restore() }()

	early := run.needsRegistry()
	if early {
		if err := run.applyIdentity(&restore); err != nil {
			return nil, err
		}
	}
	runs, err := run.shouldRun()
	if err != nil {
		return nil, err
	}
	if !runs {
		run.logSkipped()
		return nil, nil
	}
	if run.skipsForDryRun() {
		return nil, nil
	}
	if err := run.applyLateIdentity(&restore, early); err != nil {
		return nil, err
	}
	result, err := execute(run.runCtx)
	if err != nil {
		return result, err
	}
	run.recordSuccess()
	return result, nil
}
