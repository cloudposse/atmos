package hooks

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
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

// fakeStepAuth is a hand-written stepIdentityAuth. It records the identity of every call.
type fakeStepAuth struct {
	cachedErr  error
	authErr    error
	prepareErr error
	env        []string

	cachedCalls  []string
	authCalls    []string
	prepareCalls []string
	baseEnv      []string
}

func (f *fakeStepAuth) GetCachedCredentials(_ context.Context, identity string) (*types.WhoamiInfo, error) {
	f.cachedCalls = append(f.cachedCalls, identity)
	if f.cachedErr != nil {
		return nil, f.cachedErr
	}
	return &types.WhoamiInfo{}, nil
}

func (f *fakeStepAuth) Authenticate(_ context.Context, identity string) (*types.WhoamiInfo, error) {
	f.authCalls = append(f.authCalls, identity)
	if f.authErr != nil {
		return nil, f.authErr
	}
	return &types.WhoamiInfo{}, nil
}

func (f *fakeStepAuth) PrepareShellEnvironment(_ context.Context, identity string, currentEnv []string) ([]string, error) {
	f.prepareCalls = append(f.prepareCalls, identity)
	f.baseEnv = currentEnv
	if f.prepareErr != nil {
		return nil, f.prepareErr
	}
	return f.env, nil
}

// installFakeAuth replaces the auth manager seam and reports how often it was called.
func installFakeAuth(t *testing.T, fake *fakeStepAuth, buildErr error) *int {
	t.Helper()
	original := newStepIdentityAuth
	built := 0
	newStepIdentityAuth = func(*ExecContext, *schema.AuthConfig) (stepIdentityAuth, error) {
		built++
		if buildErr != nil {
			return nil, buildErr
		}
		return fake, nil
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
		fake         fakeStepAuth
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
			fake:         fakeStepAuth{env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:         "explicit identity without cached credentials authenticates then applies env",
			stepIdentity: "dev",
			fake:         fakeStepAuth{cachedErr: errFakeCached, env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev", wantAuthenticate: true,
		},
		{
			name:         "explicit identity authentication failure fails the step",
			stepIdentity: "dev",
			fake:         fakeStepAuth{cachedErr: errFakeCached, authErr: errFakeAuth},
			wantBuilt:    1, wantIdentity: "dev", wantAuthenticate: true,
			wantErr: []error{errUtils.ErrAuthenticationFailed, errFakeAuth},
		},
		{
			name:         "explicit identity user abort surfaces",
			stepIdentity: "dev",
			fake:         fakeStepAuth{cachedErr: errFakeCached, authErr: errUtils.ErrUserAborted},
			wantBuilt:    1, wantIdentity: "dev", wantAuthenticate: true,
			wantErr: []error{errUtils.ErrUserAborted},
		},
		{
			name:         "explicit identity env preparation failure fails the step",
			stepIdentity: "dev",
			fake:         fakeStepAuth{prepareErr: errFakePrepare},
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
			fake:      fakeStepAuth{env: identityEnv},
			wantBuilt: 1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:      "inherited identity without cached credentials never authenticates",
			section:   authSection(map[string]bool{"dev": true}),
			fake:      fakeStepAuth{cachedErr: errFakeCached, env: identityEnv},
			wantBuilt: 1, wantIdentity: "dev",
		},
		{
			name:      "inherited identity ignores a failure to prepare the environment",
			section:   authSection(map[string]bool{"dev": true}),
			fake:      fakeStepAuth{prepareErr: errFakePrepare},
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
			fake:    fakeStepAuth{env: identityEnv},
		},
		{
			name:    "no default identity inherits none",
			section: authSection(map[string]bool{"a": false}),
			fake:    fakeStepAuth{env: identityEnv},
		},
		{
			name: "no auth section never builds a manager",
			fake: fakeStepAuth{env: identityEnv},
		},
		{
			name:        "CLI identity is inherited in preference to the default",
			section:     authSection(map[string]bool{"dev": true, "prod": false}),
			cliIdentity: "prod",
			fake:        fakeStepAuth{env: identityEnv},
			wantBuilt:   1, wantApplied: true, wantIdentity: "prod",
		},
		{
			name:         "step identity wins over the CLI identity",
			cliIdentity:  "prod",
			stepIdentity: "dev",
			fake:         fakeStepAuth{env: identityEnv},
			wantBuilt:    1, wantApplied: true, wantIdentity: "dev",
		},
		{
			name:         "disabled authentication skips even an explicit step identity",
			section:      authSection(map[string]bool{"dev": true}),
			cliIdentity:  cfg.IdentityFlagDisabledValue,
			stepIdentity: "dev",
			fake:         fakeStepAuth{env: identityEnv},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := tt.fake
			built := installFakeAuth(t, &fake, tt.buildErr)
			ctx := newIdentityExecContext(tt.section, tt.cliIdentity)
			vars := runnerstep.NewVariables()
			vars.Env = map[string]string{"BEFORE": "1", "SHARED": "orig"}
			step := &schema.WorkflowStep{Name: "build", Identity: tt.stepIdentity}

			restore, err := applyStepIdentity(ctx, vars, step)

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
	fake := &fakeStepAuth{env: []string{"A=1"}}
	built := installFakeAuth(t, fake, nil)
	step := &schema.WorkflowStep{Identity: "dev"}

	for name, call := range map[string]func() (func(), error){
		"nil ctx":  func() (func(), error) { return applyStepIdentity(nil, runnerstep.NewVariables(), step) },
		"nil step": func() (func(), error) { return applyStepIdentity(&ExecContext{}, runnerstep.NewVariables(), nil) },
		"nil vars": func() (func(), error) { return applyStepIdentity(&ExecContext{}, nil, step) },
	} {
		t.Run(name, func(t *testing.T) {
			restore, err := call()
			require.NoError(t, err)
			require.NotNil(t, restore)
			restore()
		})
	}
	assert.Zero(t, *built)
}

func TestApplyStepIdentityInvalidAuthSection(t *testing.T) {
	fake := &fakeStepAuth{}
	built := installFakeAuth(t, fake, nil)
	ctx := newIdentityExecContext(map[string]any{"identities": "not-a-map"}, "")
	vars := runnerstep.NewVariables()

	_, err := applyStepIdentity(ctx, vars, &schema.WorkflowStep{Name: "build"})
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
	fake := &fakeStepAuth{env: []string{"DOCKER_CONFIG=/identity"}}
	built := installFakeAuth(t, fake, nil)
	step := &schema.WorkflowStep{Name: "build", Identity: "dev", When: schema.MustCondition("never")}
	run, _, _ := newHookStepRun(t, &imageProbe{}, step)

	executed := 0
	result, err := runHookStep(run, func() (*runnerstep.StepResult, error) {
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
	fake := &fakeStepAuth{env: []string{"DOCKER_CONFIG=/identity"}}
	installFakeAuth(t, fake, nil)
	step := &schema.WorkflowStep{Name: "build", Identity: "dev"}
	run, vars, _ := newHookStepRun(t, &imageProbe{}, step)

	var seen map[string]string
	_, err := runHookStep(run, func() (*runnerstep.StepResult, error) {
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
			fake := &fakeStepAuth{env: []string{"DOCKER_CONFIG=/identity"}}
			built := installFakeAuth(t, fake, nil)
			prober := &imageProbe{exists: tt.imageExists}
			step := &schema.WorkflowStep{
				Name: "build", Identity: "dev",
				Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}},
			}
			run, vars, stateDir := newHookStepRun(t, prober, step)

			executed := 0
			var execEnv string
			result, err := runHookStep(run, func() (*runnerstep.StepResult, error) {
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
	fake := &fakeStepAuth{cachedErr: errFakeCached, authErr: errFakeAuth}
	installFakeAuth(t, fake, nil)
	prober := &imageProbe{}
	step := &schema.WorkflowStep{Name: "build", Identity: "dev", Artifacts: &schema.Artifacts{Images: []string{"r/app:1"}}}
	run, vars, _ := newHookStepRun(t, prober, step)

	executed := 0
	_, err := runHookStep(run, func() (*runnerstep.StepResult, error) {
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
