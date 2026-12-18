package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests rely on.
var (
	_ = schema.Identity{Default: true}
	_ = schema.AuthConfig{Identities: map[string]schema.Identity{}}
	_ = schema.Artifacts{Images: []string{}}
)

var (
	errFakeCached  = errors.New("no cached credentials")
	errFakeAuth    = errors.New("sso login failed")
	errFakePrepare = errors.New("cannot prepare env")
	errFakeBuild   = errors.New("cannot build manager")
)

// stepAuthScript scripts the generated stepIdentityAuth mock: it sets what each call returns and
// records the identity and context of every call.
type stepAuthScript struct {
	cachedErr   error
	authErr     error
	prepareErr  error
	env         []string
	launchCheck func(context.Context, string, []string) error

	cachedCalls  []string
	authCalls    []string
	prepareCalls []string
	baseEnv      []string
	// ctxs holds the context of every call, in call order.
	ctxs []context.Context
	// authConfig is the auth configuration the manager was last built from.
	authConfig *schema.AuthConfig
}

// mock builds the generated mock manager that follows the script.
func (s *stepAuthScript) mock(t *testing.T) *MockstepIdentityAuth {
	t.Helper()
	manager := NewMockstepIdentityAuth(gomock.NewController(t))
	manager.EXPECT().GetCachedCredentials(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, identity string) (*types.WhoamiInfo, error) {
			s.cachedCalls = append(s.cachedCalls, identity)
			s.ctxs = append(s.ctxs, ctx)
			if s.cachedErr != nil {
				return nil, s.cachedErr
			}
			return &types.WhoamiInfo{}, nil
		},
	).AnyTimes()
	manager.EXPECT().Authenticate(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, identity string) (*types.WhoamiInfo, error) {
			s.authCalls = append(s.authCalls, identity)
			s.ctxs = append(s.ctxs, ctx)
			if s.authErr != nil {
				return nil, s.authErr
			}
			return &types.WhoamiInfo{}, nil
		},
	).AnyTimes()
	manager.EXPECT().PrepareShellEnvironment(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, identity string, currentEnv []string) ([]string, error) {
			s.prepareCalls = append(s.prepareCalls, identity)
			s.ctxs = append(s.ctxs, ctx)
			s.baseEnv = currentEnv
			if s.prepareErr != nil {
				return nil, s.prepareErr
			}
			return s.env, nil
		},
	).AnyTimes()
	manager.EXPECT().withCredentialLaunch(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, identity string) context.Context {
			if s.launchCheck == nil {
				return ctx
			}
			return guard.WithCredentialLaunchCheck(ctx, func(ctx context.Context, env []string) error {
				return s.launchCheck(ctx, identity, env)
			})
		},
	).AnyTimes()
	return manager
}

// installStepAuthMock replaces the auth manager seam with the scripted mock and reports how
// often the seam was called. The script keeps the auth configuration of the last call.
func installStepAuthMock(t *testing.T, script *stepAuthScript, buildErr error) *int {
	t.Helper()
	original := newStepIdentityAuth
	built := 0
	manager := script.mock(t)
	newStepIdentityAuth = func(_ *ExecContext, authConfig *schema.AuthConfig) (stepIdentityAuth, error) {
		built++
		script.authConfig = authConfig
		if buildErr != nil {
			return nil, buildErr
		}
		return manager, nil
	}
	t.Cleanup(func() { newStepIdentityAuth = original })
	return &built
}

// authSection builds a component auth section; the value says whether the identity is the default.
func authSection(identities map[string]bool) map[string]any {
	ids := map[string]any{}
	for name, isDefault := range identities {
		ids[name] = map[string]any{"kind": "aws/user", "default": isDefault}
	}
	return map[string]any{"identities": ids}
}

func newIdentityExecContext(section map[string]any, cliIdentity string) *ExecContext {
	return &ExecContext{
		HookName: "build-image",
		Info:     &schema.ConfigAndStacksInfo{ComponentAuthSection: section, Identity: cliIdentity},
	}
}

func TestApplyStepIdentity(t *testing.T) {
	originalEnv := map[string]string{"BEFORE": "1", "SHARED": "orig"}
	identityEnv := []string{"DOCKER_CONFIG=/identity/docker", "SHARED=changed"}
	identityEnvMap := map[string]string{"DOCKER_CONFIG": "/identity/docker", "SHARED": "changed"}

	tests := []struct {
		name         string
		section      map[string]any
		cliIdentity  string
		stepIdentity string
		fake         stepAuthScript
		buildErr     error

		wantBuilt        int
		wantApplied      bool
		wantIdentity     string
		wantAuthenticate bool
		wantErr          []error
	}{
		{
			name:         "explicit identity with cached credentials applies its env",
			stepIdentity: "dev",
			fake:         stepAuthScript{env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:         "explicit identity without cached credentials authenticates then applies env",
			stepIdentity: "dev",
			fake:         stepAuthScript{cachedErr: errFakeCached, env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev", wantAuthenticate: true,
		},
		{
			name:         "explicit identity authentication failure fails the step",
			stepIdentity: "dev",
			fake:         stepAuthScript{cachedErr: errFakeCached, authErr: errFakeAuth},
			wantBuilt:    1, wantIdentity: "dev", wantAuthenticate: true,
			wantErr: []error{errUtils.ErrAuthenticationFailed, errFakeAuth},
		},
		{
			name:         "explicit identity user abort surfaces",
			stepIdentity: "dev",
			fake:         stepAuthScript{cachedErr: errFakeCached, authErr: errUtils.ErrUserAborted},
			wantBuilt:    1, wantIdentity: "dev", wantAuthenticate: true,
			wantErr: []error{errUtils.ErrUserAborted},
		},
		{
			name:         "explicit identity env preparation failure fails the step",
			stepIdentity: "dev",
			fake:         stepAuthScript{prepareErr: errFakePrepare},
			wantBuilt:    1, wantIdentity: "dev",
			wantErr: []error{errUtils.ErrAuthenticationFailed, errFakePrepare},
		},
		{
			name:         "explicit identity with manager construction failure wraps ErrAuthManager",
			stepIdentity: "dev",
			buildErr:     errFakeBuild,
			wantBuilt:    1,
			wantErr:      []error{errUtils.ErrAuthManager, errFakeBuild},
		},
		{
			name:      "inherited default identity with cached credentials applies its env",
			section:   authSection(map[string]bool{"dev": true, "other": false}),
			fake:      stepAuthScript{env: identityEnv},
			wantBuilt: 1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:      "inherited identity without cached credentials never authenticates",
			section:   authSection(map[string]bool{"dev": true}),
			fake:      stepAuthScript{cachedErr: errFakeCached, env: identityEnv},
			wantBuilt: 1, wantIdentity: "dev",
		},
		{
			name:      "inherited identity ignores a failure to prepare the environment",
			section:   authSection(map[string]bool{"dev": true}),
			fake:      stepAuthScript{prepareErr: errFakePrepare},
			wantBuilt: 1, wantIdentity: "dev",
		},
		{
			name:      "inherited identity ignores a manager construction failure",
			section:   authSection(map[string]bool{"dev": true}),
			buildErr:  errFakeBuild,
			wantBuilt: 1,
		},
		{
			name:    "two default identities inherit none and never build a manager",
			section: authSection(map[string]bool{"a": true, "b": true}),
			fake:    stepAuthScript{env: identityEnv},
		},
		{
			name:    "no default identity inherits none",
			section: authSection(map[string]bool{"a": false}),
			fake:    stepAuthScript{env: identityEnv},
		},
		{
			name: "no auth section never builds a manager",
			fake: stepAuthScript{env: identityEnv},
		},
		{
			name:        "CLI identity is inherited in preference to the default",
			section:     authSection(map[string]bool{"dev": true, "prod": false}),
			cliIdentity: "prod",
			fake:        stepAuthScript{env: identityEnv},
			wantBuilt:   1, wantApplied: true, wantIdentity: "prod",
		},
		{
			name:         "step identity wins over the CLI identity",
			cliIdentity:  "prod",
			stepIdentity: "dev",
			fake:         stepAuthScript{env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:         "disabled authentication skips even an explicit step identity",
			section:      authSection(map[string]bool{"dev": true}),
			cliIdentity:  cfg.IdentityFlagDisabledValue,
			stepIdentity: "dev",
			fake:         stepAuthScript{env: identityEnv},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := tt.fake
			built := installStepAuthMock(t, &fake, tt.buildErr)
			ctx := newIdentityExecContext(tt.section, tt.cliIdentity)
			vars := runnerstep.NewVariables()
			vars.Env = map[string]string{"BEFORE": "1", "SHARED": "orig"}
			step := &schema.WorkflowStep{Name: "build", Identity: tt.stepIdentity}

			_, restore, err := applyStepIdentity(context.Background(), ctx, vars, step)

			assert.Equal(t, tt.wantBuilt, *built, "auth manager construction count")
			if len(tt.wantErr) > 0 {
				require.Error(t, err)
				for _, want := range tt.wantErr {
					assert.ErrorIs(t, err, want)
				}
				assert.Equal(t, originalEnv, vars.Env, "env is unchanged when applying the identity fails")
				require.NotNil(t, restore)
				restore()
				assert.Equal(t, originalEnv, vars.Env)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, restore)

			if tt.wantApplied {
				assert.Equal(t, identityEnvMap, vars.Env, "identity env replaces the subprocess env")
				assert.NotContains(t, vars.Env, "BEFORE", "keys outside the identity env are absent while applied")
				assert.Equal(t, []string{"BEFORE=1", "SHARED=orig"}, fake.baseEnv, "identity env is prepared on top of the step env")
			} else {
				assert.Equal(t, originalEnv, vars.Env, "env is unchanged when no identity applies")
			}
			restore()
			assert.Equal(t, originalEnv, vars.Env, "restore brings back the previous env")
			assert.NotContains(t, vars.Env, "DOCKER_CONFIG")

			if tt.wantIdentity != "" {
				assert.Equal(t, []string{tt.wantIdentity}, fake.cachedCalls)
			} else {
				assert.Empty(t, fake.cachedCalls)
			}
			if tt.wantAuthenticate {
				assert.Equal(t, []string{tt.wantIdentity}, fake.authCalls)
			} else {
				assert.Empty(t, fake.authCalls, "Authenticate must not be called")
			}
		})
	}
}

func TestApplyStepIdentityNilInputs(t *testing.T) {
	fake := &stepAuthScript{env: []string{"A=1"}}
	built := installStepAuthMock(t, fake, nil)
	step := &schema.WorkflowStep{Identity: "dev"}

	for name, call := range map[string]func() (context.Context, func(), error){
		"nil ctx": func() (context.Context, func(), error) {
			return applyStepIdentity(context.Background(), nil, runnerstep.NewVariables(), step)
		},
		"nil step": func() (context.Context, func(), error) {
			return applyStepIdentity(context.Background(), &ExecContext{}, runnerstep.NewVariables(), nil)
		},
		"nil vars": func() (context.Context, func(), error) {
			return applyStepIdentity(context.Background(), &ExecContext{}, nil, step)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, restore, err := call()
			require.NoError(t, err)
			require.NotNil(t, restore)
			restore()
		})
	}
	assert.Zero(t, *built)
}

func TestHookEnginesCheckFinalEnvironmentWithPreparedIdentity(t *testing.T) {
	const inheritedIdentity = "component"
	const explicitIdentity = "hook"
	tests := []struct {
		name     string
		ctx      *ExecContext
		run      func(*ExecContext) (*Output, error)
		identity string
	}{
		{
			name: "single script step with explicit identity",
			ctx: stepExecContext(&Hook{Kind: stepKindName, Type: "script", OnFailure: OnFailureFail, With: map[string]any{
				"interpreter": "sh", "script": "echo unexpected", "identity": explicitIdentity, "env": map[string]string{"LAUNCH_OVERRIDE": "final"},
			}}),
			run: stepEngine{}.Run, identity: explicitIdentity,
		},
		{
			name: "step list with inherited identity",
			ctx: stepsExecContext(&Hook{Kind: stepsKindName, OnFailure: OnFailureFail, With: []any{
				map[string]any{"type": "shell", "command": "echo unexpected", "env": map[string]string{"LAUNCH_OVERRIDE": "final"}},
			}}),
			run: stepsEngine{}.Run, identity: inheritedIdentity,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.ctx.Info.Identity = inheritedIdentity
			checks := 0
			fake := &stepAuthScript{
				env: []string{"LAUNCH_BASE=prepared"},
				launchCheck: func(_ context.Context, identity string, env []string) error {
					checks++
					assert.Equal(t, tt.identity, identity)
					assert.Contains(t, env, "LAUNCH_BASE=prepared")
					assert.Contains(t, env, "LAUNCH_OVERRIDE=final")
					return errUtils.ErrPolicyDenied
				},
			}
			installStepAuthMock(t, fake, nil)
			_, err := tt.run(tt.ctx)
			require.ErrorIs(t, err, errUtils.ErrPolicyDenied)
			assert.Equal(t, []string{tt.identity}, fake.prepareCalls)
			assert.Equal(t, 1, checks)
		})
	}
}

func TestStepIdentityDoesNotSuppressPolicyDenials(t *testing.T) {
	t.Cleanup(guard.SaveHooks())
	guard.SetEvaluator(func(context.Context, string, json.RawMessage) error {
		return errUtils.ErrPolicyDenied
	})
	denial := guard.Credentials(t.Context(), &guard.CredentialsInput{Delivery: guard.CredentialEnvironmentDelivery})
	require.ErrorIs(t, denial, errUtils.ErrPolicyDenied)
	require.True(t, guard.IsCredentialPolicyFailure(denial))

	for _, tt := range []struct {
		name       string
		explicit   bool
		cachedErr  error
		prepareErr error
	}{
		{name: "explicit cached denial", explicit: true, cachedErr: denial},
		{name: "inherited cached denial", cachedErr: denial},
		{name: "inherited environment denial", prepareErr: denial},
		{name: "inherited auth policy denial", prepareErr: errUtils.ErrPolicyDenied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := &stepAuthScript{cachedErr: tt.cachedErr, prepareErr: tt.prepareErr}
			identity := stepIdentity{name: "hook", explicit: tt.explicit}
			env, err := identity.prepare(t.Context(), fake.mock(t), nil)
			require.ErrorIs(t, err, errUtils.ErrPolicyDenied)
			assert.Nil(t, env)
			assert.Empty(t, fake.authCalls)
			if tt.cachedErr != nil {
				assert.Empty(t, fake.prepareCalls)
			}
		})
	}
}

func TestApplyStepIdentityInvalidAuthSection(t *testing.T) {
	fake := &stepAuthScript{}
	built := installStepAuthMock(t, fake, nil)
	ctx := newIdentityExecContext(map[string]any{"identities": "not-a-map"}, "")
	vars := runnerstep.NewVariables()

	_, _, err := applyStepIdentity(context.Background(), ctx, vars, &schema.WorkflowStep{Name: "build"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
	assert.Zero(t, *built)
}

func TestComponentAuthConfig(t *testing.T) {
	tests := []struct {
		name       string
		ctx        *ExecContext
		wantErr    error
		wantNames  []string
		wantNilCfg bool
	}{
		{name: "nil info yields an empty config", ctx: &ExecContext{}},
		{name: "empty section yields an empty config", ctx: newIdentityExecContext(map[string]any{}, "")},
		{
			name:      "identities are decoded",
			ctx:       newIdentityExecContext(authSection(map[string]bool{"dev": true, "prod": false}), ""),
			wantNames: []string{"dev", "prod"},
		},
		{
			name:       "undecodable section is an invalid auth config",
			ctx:        newIdentityExecContext(map[string]any{"identities": "bad"}, ""),
			wantErr:    errUtils.ErrInvalidAuthConfig,
			wantNilCfg: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := componentAuthConfig(tt.ctx)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			names := make([]string, 0, len(got.Identities))
			for name := range got.Identities {
				names = append(names, name)
			}
			assert.ElementsMatch(t, tt.wantNames, names)
		})
	}
}

func TestComponentIdentity(t *testing.T) {
	tests := []struct {
		name string
		ctx  *ExecContext
		auth *schema.AuthConfig
		want string
	}{
		{name: "CLI identity wins", ctx: newIdentityExecContext(nil, " prod "), auth: &schema.AuthConfig{Identities: map[string]schema.Identity{"dev": {Default: true}}}, want: "prod"},
		{name: "single default identity", ctx: newIdentityExecContext(nil, ""), auth: &schema.AuthConfig{Identities: map[string]schema.Identity{"dev": {Default: true}, "x": {}}}, want: "dev"},
		{name: "two defaults yield none", ctx: newIdentityExecContext(nil, ""), auth: &schema.AuthConfig{Identities: map[string]schema.Identity{"a": {Default: true}, "b": {Default: true}}}, want: ""},
		{name: "no defaults yield none", ctx: newIdentityExecContext(nil, ""), auth: &schema.AuthConfig{Identities: map[string]schema.Identity{"a": {}}}, want: ""},
		{name: "nil auth config yields none", ctx: newIdentityExecContext(nil, ""), auth: nil, want: ""},
		{name: "nil info yields none", ctx: &ExecContext{}, auth: &schema.AuthConfig{}, want: ""},
		{name: "nil info still finds the default", ctx: &ExecContext{}, auth: &schema.AuthConfig{Identities: map[string]schema.Identity{"a": {Default: true}}}, want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, componentIdentity(tt.ctx, tt.auth))
		})
	}
}

// imageProbe records every registry lookup and the env it was given.
type imageProbe struct {
	exists bool
	err    error
	images []string
	envs   []map[string]string
}

func (p *imageProbe) probe(_ context.Context, image string, env map[string]string) (bool, error) {
	p.images = append(p.images, image)
	p.envs = append(p.envs, env)
	return p.exists, p.err
}

// stateFileCount counts the freshness state files under dir.
func stateFileCount(t *testing.T, dir string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	require.NoError(t, err)
	return count
}

func newHookStepRun(t *testing.T, prober *imageProbe, step *schema.WorkflowStep) (*hookStepRun, *runnerstep.Variables, string) {
	t.Helper()
	stateDir := t.TempDir()
	step.WorkingDirectory = t.TempDir()
	vars := runnerstep.NewVariables()
	vars.Env = map[string]string{"BEFORE": "1"}
	ctx := newIdentityExecContext(nil, "")
	ctx.Event = HookEvent("before.terraform.plan")
	ctx.Outcome = Outcome{Status: RunSuccess}
	policy := hookStepPolicy{
		checker:  freshness.NewChecker(freshness.WithImageProber(prober.probe)),
		stateDir: stateDir,
		scope:    "hook:test",
	}
	return &hookStepRun{ctx: ctx, vars: vars, policy: policy, step: step}, vars, stateDir
}

func TestRunHookStepSkippedWithoutImagesNeverAuthenticates(t *testing.T) {
	fake := &stepAuthScript{env: []string{"DOCKER_CONFIG=/identity"}}
	built := installStepAuthMock(t, fake, nil)
	step := &schema.WorkflowStep{Name: "build", Identity: "dev", When: schema.MustCondition("never")}
	run, _, _ := newHookStepRun(t, &imageProbe{}, step)

	executed := 0
	result, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		executed++
		return runnerstep.NewStepResult("ok"), nil
	})
	require.NoError(t, err)
	assert.Nil(t, result)
	assert.Zero(t, executed, "a skipped step does not execute")
	assert.Zero(t, *built, "a skipped step without images never builds an auth manager")
	assert.Empty(t, fake.cachedCalls)
	assert.Empty(t, fake.authCalls)
}

func TestRunHookStepWithoutImagesAppliesIdentityAfterWhen(t *testing.T) {
	fake := &stepAuthScript{env: []string{"DOCKER_CONFIG=/identity"}}
	installStepAuthMock(t, fake, nil)
	step := &schema.WorkflowStep{Name: "build", Identity: "dev"}
	run, vars, _ := newHookStepRun(t, &imageProbe{}, step)

	var seen map[string]string
	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		seen = map[string]string{"DOCKER_CONFIG": vars.Env["DOCKER_CONFIG"], "BEFORE": vars.Env["BEFORE"]}
		return runnerstep.NewStepResult("ok"), nil
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"DOCKER_CONFIG": "/identity", "BEFORE": ""}, seen)
	assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env, "env is restored after the step")
}

func TestRunHookStepWithImages(t *testing.T) {
	tests := []struct {
		name         string
		imageExists  bool
		executeErr   error
		wantExecuted int
		wantErr      error
		wantState    bool
	}{
		{name: "image exists so the step is skipped", imageExists: true, wantExecuted: 0},
		{name: "image missing so the step runs", imageExists: false, wantExecuted: 1, wantState: true},
		{name: "execute error is returned and success is not recorded", imageExists: false, executeErr: errFakeBuild, wantExecuted: 1, wantErr: errFakeBuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &stepAuthScript{env: []string{"DOCKER_CONFIG=/identity"}}
			built := installStepAuthMock(t, fake, nil)
			prober := &imageProbe{exists: tt.imageExists}
			step := &schema.WorkflowStep{
				Name: "build", Identity: "dev",
				Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}},
			}
			run, vars, stateDir := newHookStepRun(t, prober, step)

			executed := 0
			var execEnv string
			result, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
				executed++
				execEnv = vars.Env["DOCKER_CONFIG"]
				if tt.executeErr != nil {
					return nil, tt.executeErr
				}
				return runnerstep.NewStepResult("ok"), nil
			})

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, 1, *built, "identity applied once")
			require.Equal(t, []string{"registry.example.com/app:1"}, prober.images)
			require.Len(t, prober.envs, 1)
			assert.Equal(t, "/identity", prober.envs[0]["DOCKER_CONFIG"], "freshness lookup sees the identity env (identity applied before the decision)")
			assert.Equal(t, tt.wantExecuted, executed)
			if tt.wantExecuted > 0 {
				assert.Equal(t, "/identity", execEnv, "step runs with the identity env")
				if tt.executeErr == nil {
					require.NotNil(t, result)
				}
			} else {
				assert.Nil(t, result)
			}
			assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env, "env is restored after the step, skipped or not")
			if tt.wantState {
				assert.Positive(t, stateFileCount(t, stateDir), "success is recorded")
			} else {
				assert.Zero(t, stateFileCount(t, stateDir), "nothing is recorded for a skipped or failed step")
			}
		})
	}
}

func TestRunHookStepImagesIdentityFailureFailsStep(t *testing.T) {
	fake := &stepAuthScript{cachedErr: errFakeCached, authErr: errFakeAuth}
	installStepAuthMock(t, fake, nil)
	prober := &imageProbe{}
	step := &schema.WorkflowStep{Name: "build", Identity: "dev", Artifacts: &schema.Artifacts{Images: []string{"r/app:1"}}}
	run, vars, _ := newHookStepRun(t, prober, step)

	executed := 0
	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		executed++
		return runnerstep.NewStepResult("ok"), nil
	})
	require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	assert.Zero(t, executed)
	assert.Empty(t, prober.images, "the registry is not probed when the identity cannot be applied")
	assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env)
}

// The auth section's map form cannot carry the edition pin, so the hook step restores it from
// the project configuration before it builds an auth manager.
func TestComponentAuthConfig_RestoresEditionPin(t *testing.T) {
	ctx := newIdentityExecContext(authSection(map[string]bool{"dev": true}), "")

	got, err := componentAuthConfig(ctx)
	require.NoError(t, err)
	assert.Empty(t, got.Edition, "no project configuration means no pin")

	ctx.AtmosConfig = &schema.AtmosConfiguration{Edition: "2026-12-07"}
	got, err = componentAuthConfig(ctx)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-07", got.Edition)
	assert.Contains(t, got.Identities, "dev")
}
