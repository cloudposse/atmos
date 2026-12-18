package hooks

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests rely on.
var (
	_ = schema.AtmosConfiguration{Auth: schema.AuthConfig{}, Edition: ""}
	_ = schema.WorkflowStep{Identity: "", When: schema.Condition{}}
)

// A step `timeout:` deadline reaches every auth call, so a pending authorization ends with it.
func TestApplyStepIdentityPassesStepContextToAuth(t *testing.T) {
	script := &stepAuthScript{cachedErr: errFakeCached, env: []string{"A=1"}}
	installStepAuthMock(t, script, nil)
	deadline := time.Now().Add(time.Hour)
	runCtx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	vars := runnerstep.NewVariables()

	_, restore, err := applyStepIdentity(runCtx, newIdentityExecContext(nil, ""), vars, &schema.WorkflowStep{Name: "build", Identity: "dev"})
	require.NoError(t, err)
	defer restore()

	assert.Equal(t, []string{"dev"}, script.authCalls)
	require.Len(t, script.ctxs, 3, "cached lookup, authentication and environment preparation")
	for i, ctx := range script.ctxs {
		got, ok := ctx.Deadline()
		require.True(t, ok, "auth call %d receives the step deadline", i)
		assert.Equal(t, deadline, got)
	}
}

// Without a step context there is no deadline to pass, and authentication still runs.
func TestApplyStepIdentityWithoutStepContextHasNoDeadline(t *testing.T) {
	script := &stepAuthScript{cachedErr: errFakeCached, env: []string{"A=1"}}
	installStepAuthMock(t, script, nil)
	step := &schema.WorkflowStep{Name: "build", Identity: "dev"}
	run, _, _ := newHookStepRun(t, &imageProbe{}, step)

	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) { return runnerstep.NewStepResult("ok"), nil })
	require.NoError(t, err)

	require.Len(t, script.ctxs, 3)
	for i, ctx := range script.ctxs {
		require.NotNil(t, ctx, "auth call %d receives a usable context", i)
		_, ok := ctx.Deadline()
		assert.False(t, ok, "auth call %d has no deadline", i)
	}
}

// runHookStep hands its step context to authentication, early (images) and late alike.
func TestRunHookStepPassesStepContextToAuth(t *testing.T) {
	for name, artifacts := range map[string]*schema.Artifacts{
		"late identity":  nil,
		"early identity": {Images: []string{"registry.example.com/app:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			script := &stepAuthScript{cachedErr: errFakeCached, env: []string{"A=1"}}
			installStepAuthMock(t, script, nil)
			step := &schema.WorkflowStep{Name: "build", Identity: "dev", Artifacts: artifacts}
			run, _, _ := newHookStepRun(t, &imageProbe{}, step)
			runCtx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			run.runCtx = runCtx

			_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) { return runnerstep.NewStepResult("ok"), nil })
			require.NoError(t, err)

			require.NotEmpty(t, script.ctxs)
			for i, ctx := range script.ctxs {
				_, ok := ctx.Deadline()
				assert.True(t, ok, "auth call %d receives the step deadline", i)
			}
		})
	}
}

func globalAuthAtmosConfig() *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{
		Edition: "2026-12-07",
		Auth: schema.AuthConfig{
			Realm:      "acme",
			Identities: map[string]schema.Identity{"dev": {Kind: "aws/user"}},
		},
	}
}

// A hook with no component auth section (a repository-level operation hook) resolves a step
// identity from the project's global auth configuration.
func TestComponentAuthConfig_FallsBackToGlobalAuth(t *testing.T) {
	ctx := newIdentityExecContext(nil, "")
	ctx.AtmosConfig = globalAuthAtmosConfig()

	got, err := componentAuthConfig(ctx)
	require.NoError(t, err)
	assert.Contains(t, got.Identities, "dev")
	assert.Equal(t, "acme", got.Realm)
	assert.Equal(t, "2026-12-07", got.Edition, "the edition pin is retained")

	// The result is a copy: changing it never changes the project configuration.
	got.Identities["other"] = schema.Identity{Kind: "aws/user"}
	got.Realm = "changed"
	assert.NotContains(t, ctx.AtmosConfig.Auth.Identities, "other")
	assert.Equal(t, "acme", ctx.AtmosConfig.Auth.Realm)

	// A change to the project configuration made later does not reach an earlier result.
	ctx.AtmosConfig.Auth.Identities["late"] = schema.Identity{Kind: "aws/user"}
	assert.NotContains(t, got.Identities, "late")

	// A nil Info is the same case.
	ctx.Info = nil
	got, err = componentAuthConfig(ctx)
	require.NoError(t, err)
	assert.Contains(t, got.Identities, "dev")
}

// A component auth section is used as it is: the global configuration is not consulted.
func TestComponentAuthConfig_ComponentSectionWinsOverGlobalAuth(t *testing.T) {
	ctx := newIdentityExecContext(authSection(map[string]bool{"component-id": true}), "")
	ctx.AtmosConfig = globalAuthAtmosConfig()

	got, err := componentAuthConfig(ctx)
	require.NoError(t, err)
	assert.Contains(t, got.Identities, "component-id")
	assert.NotContains(t, got.Identities, "dev")
	assert.Equal(t, "2026-12-07", got.Edition)
}

// The auth manager of an operation hook step is built from the global auth configuration.
func TestApplyStepIdentityOperationHookUsesGlobalAuth(t *testing.T) {
	script := &stepAuthScript{env: []string{"A=1"}}
	built := installStepAuthMock(t, script, nil)
	ctx := newIdentityExecContext(nil, "")
	ctx.AtmosConfig = globalAuthAtmosConfig()
	vars := runnerstep.NewVariables()

	_, restore, err := applyStepIdentity(context.Background(), ctx, vars, &schema.WorkflowStep{Name: "notify", Identity: "dev"})
	require.NoError(t, err)
	defer restore()

	assert.Equal(t, 1, *built)
	require.NotNil(t, script.authConfig)
	assert.Contains(t, script.authConfig.Identities, "dev")
	assert.Equal(t, []string{"dev"}, script.prepareCalls)
	assert.Equal(t, "1", vars.Env["A"])
}

// A condition that replaces the image check needs no registry credentials: the step is decided
// without authenticating, so a disabled step is skipped even when its identity cannot log in.
func TestRunHookStepWithImagesAuthenticatesOnlyWhenConditionNeedsRegistry(t *testing.T) {
	tests := []struct {
		name         string
		when         string
		wantExecuted int
		wantProbed   bool
		wantErr      error
	}{
		{name: "never skips without authenticating", when: "never"},
		{name: "always runs and authenticates late, which fails the step", when: "always", wantErr: errUtils.ErrAuthenticationFailed},
		{name: "implicit image check authenticates before probing", wantErr: errUtils.ErrAuthenticationFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := &stepAuthScript{cachedErr: errFakeCached, authErr: errFakeAuth}
			built := installStepAuthMock(t, script, nil)
			step := &schema.WorkflowStep{Name: "build", Identity: "dev", Artifacts: &schema.Artifacts{Images: []string{"r/app:1"}}}
			if tt.when != "" {
				step.When = schema.MustCondition(tt.when)
			}
			prober := &imageProbe{}
			run, vars, _ := newHookStepRun(t, prober, step)

			executed := 0
			result, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
				executed++
				return runnerstep.NewStepResult("ok"), nil
			})

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, []string{"dev"}, script.authCalls)
			} else {
				require.NoError(t, err)
				assert.Nil(t, result)
				assert.Zero(t, *built, "a step decided without the registry never builds an auth manager")
				assert.Empty(t, script.authCalls)
			}
			assert.Zero(t, executed)
			assert.Empty(t, prober.images, "the registry is not probed")
			assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env)
		})
	}
}

// A step whose decision does not use the registry does not resolve its `env:` for a probe, so an
// `env:` entry that cannot be resolved does not fail a step that is skipped anyway.
func TestRunHookStepSkippedWithImagesDoesNotResolveProbeEnv(t *testing.T) {
	step := &schema.WorkflowStep{
		Name:      "build",
		When:      schema.MustCondition("never"),
		Artifacts: &schema.Artifacts{Images: []string{"r/app:1"}},
		Env:       map[string]string{"DOCKER_CONFIG": "{{ .missing.value }}"},
	}
	prober := &imageProbe{}
	run, _, _ := newHookStepRun(t, prober, step)

	result, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) { return runnerstep.NewStepResult("ok"), nil })
	require.NoError(t, err)
	assert.Nil(t, result)
	assert.Empty(t, prober.images)
}

// The engines start the step `timeout:` deadline before the identity is applied, with or without
// a `retry:`, so authentication is bounded by it. A step without a timeout has no deadline.
func TestStepEnginesBoundIdentityByStepTimeout(t *testing.T) {
	shellStep := func(timeout string) map[string]any {
		step := map[string]any{"command": "echo ok", "identity": "dev"}
		if timeout != "" {
			step["timeout"] = timeout
		}
		return step
	}
	listStep := func(timeout string) []any {
		step := shellStep(timeout)
		step["type"] = schema.TaskTypeShell
		return []any{step}
	}
	tests := []struct {
		name         string
		ctx          *ExecContext
		run          func(*ExecContext) (*Output, error)
		wantDeadline bool
	}{
		{name: "step with timeout", ctx: stepExecContext(&Hook{Kind: stepKindName, Type: schema.TaskTypeShell, With: shellStep("1h")}), run: stepEngine{}.Run, wantDeadline: true},
		{name: "step without timeout", ctx: stepExecContext(&Hook{Kind: stepKindName, Type: schema.TaskTypeShell, With: shellStep("")}), run: stepEngine{}.Run},
		{name: "steps with timeout", ctx: stepsExecContext(&Hook{Kind: stepsKindName, With: listStep("1h")}), run: stepsEngine{}.Run, wantDeadline: true},
		{name: "steps without timeout", ctx: stepsExecContext(&Hook{Kind: stepsKindName, With: listStep("")}), run: stepsEngine{}.Run},
		// A `kind: steps` child that omits `type:` is a shell step, so its timeout bounds identity too.
		{name: "steps with timeout and omitted type", ctx: stepsExecContext(&Hook{Kind: stepsKindName, With: []any{shellStep("1h")}}), run: stepsEngine{}.Run, wantDeadline: true},
		{name: "steps without timeout and omitted type", ctx: stepsExecContext(&Hook{Kind: stepsKindName, With: []any{shellStep("")}}), run: stepsEngine{}.Run},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := &stepAuthScript{cachedErr: errFakeCached, env: []string{"A=1"}}
			installStepAuthMock(t, script, nil)
			var stdout, stderr bytes.Buffer
			tt.ctx.Stdout, tt.ctx.Stderr = &stdout, &stderr

			_, err := tt.run(tt.ctx)
			require.NoError(t, err)

			assert.Equal(t, []string{"dev"}, script.authCalls)
			require.NotEmpty(t, script.ctxs)
			for i, ctx := range script.ctxs {
				_, ok := ctx.Deadline()
				assert.Equal(t, tt.wantDeadline, ok, "auth call %d", i)
			}
		})
	}
}

// A step without `retry:` runs once and returns its own error: starting the deadline early must
// not route it through the retry loop, which would report "max attempts (1) exceeded".
func TestStepEngineWithoutRetryReturnsStepErrorUnwrapped(t *testing.T) {
	for name, timeout := range map[string]string{"without timeout": "", "with timeout": "1h"} {
		t.Run(name, func(t *testing.T) {
			with := map[string]any{"command": "exit 3"}
			if timeout != "" {
				with["timeout"] = timeout
			}
			var stdout, stderr bytes.Buffer
			ctx := stepExecContext(&Hook{Kind: stepKindName, Type: schema.TaskTypeShell, OnFailure: OnFailureFail, With: with})
			ctx.Stdout, ctx.Stderr = &stdout, &stderr

			_, err := stepEngine{}.Run(ctx)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "max attempts")
			assert.NotErrorIs(t, err, errUtils.ErrStepTimeout)
		})
	}
}

// runUnderStepDeadline starts the `timeout:` deadline for the types that enforce it over the whole
// step, including a step whose omitted type defaults to shell. Types that give `timeout:` another
// meaning, such as sleep and http, run without that deadline.
func TestRunUnderStepDeadlineByStepType(t *testing.T) {
	tests := []struct {
		stepType     string
		wantDeadline bool
	}{
		{stepType: "", wantDeadline: true},
		{stepType: schema.TaskTypeShell, wantDeadline: true},
		{stepType: "sleep"},
		{stepType: "http"},
	}
	for _, tt := range tests {
		t.Run("type "+tt.stepType, func(t *testing.T) {
			step := &schema.WorkflowStep{Name: "s", Type: tt.stepType, Timeout: "1h"}
			called := false
			err := runUnderStepDeadline(context.Background(), step, runnerstep.NewVariables(), func(ctx context.Context) error {
				called = true
				_, ok := ctx.Deadline()
				assert.Equal(t, tt.wantDeadline, ok)
				return nil
			})
			require.NoError(t, err)
			assert.True(t, called)
		})
	}
}

// The registry check for `artifacts.images` runs under the step context, so a step deadline
// also ends a registry that does not answer. Without a step context it keeps its own cap.
func TestHookStepShouldRunPassesStepContextToRegistryProbe(t *testing.T) {
	for name, withDeadline := range map[string]bool{"step deadline": true, "no step context": false} {
		t.Run(name, func(t *testing.T) {
			probe := &contextProbe{}
			step := &schema.WorkflowStep{Name: "build", Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}}}
			run, _, _ := newHookStepRun(t, &imageProbe{}, step)
			run.policy.checker = freshness.NewChecker(freshness.WithImageProber(probe.probe))

			limit := time.Now().Add(time.Hour)
			if withDeadline {
				stepCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Second))
				defer cancel()
				run.runCtx = stepCtx
				limit = time.Now().Add(2 * time.Second)
			}

			_, err := run.shouldRun()
			require.NoError(t, err)
			require.Len(t, probe.deadlines, 1)
			if withDeadline {
				assert.True(t, probe.deadlines[0].Before(limit), "the probe must end with the step deadline")
			} else {
				assert.True(t, probe.deadlines[0].After(time.Now().Add(30*time.Second)), "the probe keeps the registry cap")
				assert.True(t, probe.deadlines[0].Before(limit))
			}
		})
	}
}

// contextProbe records the deadline each registry probe runs under.
type contextProbe struct {
	deadlines []time.Time
}

func (p *contextProbe) probe(ctx context.Context, _ string, _ map[string]string) (bool, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return false, errors.New("registry probe has no deadline")
	}
	p.deadlines = append(p.deadlines, deadline)
	return true, nil
}
