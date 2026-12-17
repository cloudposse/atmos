package hooks

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	probeImage    = "registry.example.com/app:1"
	envDockerConf = "DOCKER_CONFIG"
)

// runProbedStep runs a step that declares images through runHookStep and returns the environment
// its registry probe received.
func runProbedStep(t *testing.T, step *schema.WorkflowStep, identityEnv []string) map[string]string {
	t.Helper()
	step.Artifacts = &schema.Artifacts{Images: []string{probeImage}}
	if identityEnv != nil {
		step.Identity = "dev"
		installStepAuthMock(t, &stepAuthScript{env: identityEnv}, nil)
	}
	prober := &imageProbe{exists: true}
	run, _, _ := newHookStepRun(t, prober, step)

	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) { return runnerstep.NewStepResult("ok"), nil })
	require.NoError(t, err)
	require.Len(t, prober.envs, 1)
	return prober.envs[0]
}

func TestRunHookStepProbeEnvOverlaysStepEnv(t *testing.T) {
	tests := []struct {
		name        string
		step        *schema.WorkflowStep
		identityEnv []string
		want        map[string]string
	}{
		{
			name: "step env wins over the variables environment",
			step: &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: "/from-step"}},
			want: map[string]string{"BEFORE": "1", envDockerConf: "/from-step"},
		},
		{
			name:        "step env wins over the identity environment",
			step:        &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: "/from-step"}},
			identityEnv: []string{envDockerConf + "=/identity", "AWS_PROFILE=dev"},
			want:        map[string]string{envDockerConf: "/from-step", "AWS_PROFILE": "dev"},
		},
		{
			name:        "identity env is kept for keys the step does not set",
			step:        &schema.WorkflowStep{Name: "build", Env: map[string]string{"OTHER": "x"}},
			identityEnv: []string{envDockerConf + "=/identity"},
			want:        map[string]string{envDockerConf: "/identity", "OTHER": "x"},
		},
		{
			name: "step env values are rendered as templates",
			step: &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: `{{ "/rendered" }}`}},
			want: map[string]string{"BEFORE": "1", envDockerConf: "/rendered"},
		},
		{
			name: "literal step env values are kept as written",
			step: &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: `{{ "/rendered" }}`}, LiteralFields: []string{schema.LiteralFieldEnvPrefix + envDockerConf}},
			want: map[string]string{"BEFORE": "1", envDockerConf: `{{ "/rendered" }}`},
		},
		{
			name: "a step without env keeps the variables environment",
			step: &schema.WorkflowStep{Name: "build"},
			want: map[string]string{"BEFORE": "1"},
		},
		{
			name:        "a step without env sees the identity environment",
			step:        &schema.WorkflowStep{Name: "build"},
			identityEnv: []string{envDockerConf + "=/identity"},
			want:        map[string]string{envDockerConf: "/identity"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, runProbedStep(t, tt.step, tt.identityEnv))
		})
	}
}

func TestRunHookStepProbeEnvDoesNotMutateVariables(t *testing.T) {
	step := &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: "/from-step"}, Artifacts: &schema.Artifacts{Images: []string{probeImage}}}
	run, vars, _ := newHookStepRun(t, &imageProbe{exists: true}, step)

	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) { return runnerstep.NewStepResult("ok"), nil })
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env, "the probe overlay never leaks into the variables environment")
}

func TestRunHookStepProbeEnvResolveError(t *testing.T) {
	step := &schema.WorkflowStep{Name: "build", Env: map[string]string{envDockerConf: "{{ .unterminated"}, Artifacts: &schema.Artifacts{Images: []string{probeImage}}}
	prober := &imageProbe{exists: true}
	run, _, _ := newHookStepRun(t, prober, step)

	executed := 0
	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		executed++
		return runnerstep.NewStepResult("ok"), nil
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), envDockerConf)
	assert.Zero(t, executed)
	assert.Empty(t, prober.images, "the registry is not probed with an environment that cannot be resolved")
}

func TestRunHookStepDryRunIdentity(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		images       bool
		wantAuth     []string
		wantExecuted int
	}{
		{name: "dry-run native preview without images never authenticates", dryRun: true, wantExecuted: 1},
		{name: "dry-run native preview with images applies the identity for the registry probe", dryRun: true, images: true, wantAuth: []string{"dev"}, wantExecuted: 1},
		{name: "a normal run without images authenticates before executing", wantAuth: []string{"dev"}, wantExecuted: 1},
		{name: "a normal run with images authenticates before probing", images: true, wantAuth: []string{"dev"}, wantExecuted: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &stepAuthScript{cachedErr: errFakeCached, env: []string{envDockerConf + "=/identity"}}
			built := installStepAuthMock(t, fake, nil)
			step := &schema.WorkflowStep{Name: "build", Type: "container", Identity: "dev"}
			if tt.images {
				step.Artifacts = &schema.Artifacts{Images: []string{probeImage}}
			}
			prober := &imageProbe{}
			run, vars, _ := newHookStepRun(t, prober, step)
			run.ctx.DryRun = tt.dryRun

			executed := 0
			var execEnv string
			_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
				executed++
				execEnv = vars.Env[envDockerConf]
				return runnerstep.NewStepResult("ok"), nil
			})
			require.NoError(t, err)
			assert.Equal(t, tt.wantExecuted, executed)
			assert.Equal(t, tt.wantAuth, fake.authCalls)
			if len(tt.wantAuth) == 0 {
				assert.Zero(t, *built, "no auth manager is built when no identity is applied")
				assert.Empty(t, execEnv, "the preview runs without identity credentials")
			} else {
				assert.Equal(t, "/identity", execEnv, "the step runs with the identity env")
			}
			assert.Equal(t, map[string]string{"BEFORE": "1"}, vars.Env, "env is restored after the step")
		})
	}
}

func TestRunHookStepDryRunPreviewIgnoresIdentityFailure(t *testing.T) {
	fake := &stepAuthScript{cachedErr: errFakeCached, authErr: errFakeAuth}
	installStepAuthMock(t, fake, nil)
	step := &schema.WorkflowStep{Name: "build", Type: "container", Identity: "dev"}
	run, _, _ := newHookStepRun(t, &imageProbe{}, step)
	run.ctx.DryRun = true

	executed := 0
	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		executed++
		return runnerstep.NewStepResult("ok"), nil
	})
	require.NoError(t, err, "an authentication failure cannot prevent a preview that needs no credentials")
	assert.Equal(t, 1, executed)
	assert.Empty(t, fake.authCalls)
}
