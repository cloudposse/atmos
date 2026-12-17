package hooks

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	runnerstep "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

const envWriteMarker = "_ATMOS_TEST_WRITE_MARKER"

// markerShellStep is a shell step that runs the test binary, which creates marker (see TestMain).
func markerShellStep(t *testing.T, marker string) map[string]any {
	t.Helper()
	return map[string]any{
		"type":    "shell",
		"command": "'" + testExePath(t) + "'",
		"env":     map[string]any{envWriteMarker: marker},
	}
}

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	require.ErrorIs(t, err, os.ErrNotExist)
	return false
}

func TestStepsEngineDryRunDoesNotRunShellStep(t *testing.T) {
	tests := []struct {
		name       string
		dryRun     bool
		wantMarker bool
	}{
		{name: "dry run does not execute the step", dryRun: true, wantMarker: false},
		{name: "a normal run executes the step", dryRun: false, wantMarker: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "marker")
			ctx := stepsExecContext(&Hook{Kind: stepsKindName, With: []any{markerShellStep(t, marker)}})
			ctx.DryRun = tt.dryRun

			out, err := stepsEngine{}.Run(ctx)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.Equal(t, StatusSuccess, out.Summary.Status)
			assert.Equal(t, tt.wantMarker, fileExists(t, marker))
		})
	}
}

func TestStepEngineDryRunDoesNotRunShellStep(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		marker := filepath.Join(t.TempDir(), "marker")
		step := markerShellStep(t, marker)
		hook := &Hook{Kind: stepKindName, Type: "shell", With: map[string]any{"command": step["command"], "env": step["env"]}}
		ctx := stepExecContext(hook)
		ctx.DryRun = dryRun

		_, err := stepEngine{}.Run(ctx)
		require.NoError(t, err)
		assert.Equal(t, !dryRun, fileExists(t, marker), "dry run %v", dryRun)
	}
}

// containerBuildStep is a container build step in the shape the step registry reads: the build
// settings live under `with:` and the runtime provider is a step-level field.
func containerBuildStep(tag string) map[string]any {
	return map[string]any{
		"type":     "container",
		"action":   "build",
		"provider": "docker",
		"with": map[string]any{
			"engine":     "buildx",
			"context":    ".",
			"dockerfile": "Dockerfile",
			"tags":       []any{tag},
			"push":       true,
		},
	}
}

func TestStepsEngineDryRunPreviewsContainerBuild(t *testing.T) {
	const tag = "registry.example.com/app:1"
	buildStep := containerBuildStep(tag)

	// With no container runtime on PATH, any attempt to reach the runtime fails the step with
	// ErrRuntimeNotAvailable, so a dry run that succeeds and prints the build command never
	// called it.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ATMOS_CONTAINER_RUNTIME", "")

	var stderr bytes.Buffer
	ctx := stepsExecContext(&Hook{Kind: stepsKindName, OnFailure: OnFailureFail, With: []any{buildStep}})
	ctx.DryRun = true
	ctx.Stderr = &stderr
	out, err := stepsEngine{}.Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, StatusSuccess, out.Summary.Status)
	preview := stderr.String()
	assert.Contains(t, preview, "docker buildx build", "the preview shows the buildx command")
	assert.Contains(t, preview, "--push", "the preview shows the build publishes")
	assert.Contains(t, preview, tag, "the preview shows the tag")

	// The same step without a dry run reaches for the runtime and fails with the runtime
	// sentinel, so the control proves the dry run is what kept it away.
	ctx = stepsExecContext(&Hook{Kind: stepsKindName, OnFailure: OnFailureFail, With: []any{buildStep}})
	_, err = stepsEngine{}.Run(ctx)
	require.ErrorIs(t, err, errUtils.ErrRuntimeNotAvailable)
}

func TestStepPreviewsNatively(t *testing.T) {
	tests := []struct {
		stepType string
		want     bool
	}{
		{stepType: "container", want: true},
		{stepType: "publish", want: true},
		{stepType: "script", want: true},
		{stepType: "artifact", want: true},
		{stepType: "shell", want: false},
		{stepType: "", want: false},
		{stepType: "atmos", want: false},
		{stepType: "exec", want: false},
		{stepType: "store", want: false},
		{stepType: "http", want: false},
		{stepType: "write", want: false},
		{stepType: "parallel", want: false},
	}
	for _, tt := range tests {
		t.Run("type "+tt.stepType, func(t *testing.T) {
			assert.Equal(t, tt.want, stepPreviewsNatively(tt.stepType))
		})
	}
}

// dryRunHookRunContext builds the context RunAll hands runHookIfMatch for a hook on event.
func dryRunHookRunContext(event HookEvent, dryRun bool) *hookRunContext {
	return &hookRunContext{
		event:       event,
		atmosConfig: &schema.AtmosConfiguration{},
		info:        &schema.ConfigAndStacksInfo{Stack: "test-stack", ComponentFromArg: "test-component", DryRun: dryRun},
		filter: hookFilter{
			event:         event.Normalize(),
			skipPredicate: NewSkipPredicate(""),
			status:        RunSuccess,
		},
		outcome: Outcome{Status: RunSuccess},
	}
}

func TestRunHookIfMatchDryRunDoesNotExecuteCommandHook(t *testing.T) {
	tests := []struct {
		name       string
		dryRun     bool
		wantMarker bool
	}{
		{name: "dry run previews the command hook", dryRun: true, wantMarker: false},
		{name: "a normal run executes the command hook", dryRun: false, wantMarker: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "marker")
			hook := Hook{
				Kind:    "command",
				Events:  []string{string(BeforeTerraformApply)},
				Command: testExePath(t),
				Env:     map[string]string{envWriteMarker: marker},
			}
			h := &Hooks{}
			err := h.runHookIfMatch("push-image", &hook, dryRunHookRunContext(BeforeTerraformApply, tt.dryRun))
			require.NoError(t, err)
			assert.Equal(t, tt.wantMarker, fileExists(t, marker))
		})
	}
}

func TestRunHookIfMatchDryRunRunsStepHooksInDryRunMode(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		marker := filepath.Join(t.TempDir(), "marker")
		hook := Hook{
			Kind:   stepsKindName,
			Events: []string{string(BeforeTerraformApply)},
			With:   []any{markerShellStep(t, marker)},
		}
		h := &Hooks{}
		err := h.runHookIfMatch("steps-hook", &hook, dryRunHookRunContext(BeforeTerraformApply, dryRun))
		require.NoError(t, err)
		assert.Equal(t, !dryRun, fileExists(t, marker), "dry run %v", dryRun)
	}
}

func TestPreviewMessage(t *testing.T) {
	assert.Equal(t,
		"Hook preview (not executed): push-image (kind command, event before.terraform.apply)",
		previewMessage("push-image", "command", BeforeTerraformApply))
	assert.Equal(t,
		"Hook preview (not executed): push-image (kind command, event before.terraform.apply)",
		previewMessage("push-image", "command", BeforeTerraformDeploy), "aliases are reported as the event that fires")
}

func TestIsStepEngine(t *testing.T) {
	stepKind, _ := GetKind(stepKindName)
	stepsKind, _ := GetKind(stepsKindName)
	assert.True(t, isStepEngine(stepKind))
	assert.True(t, isStepEngine(stepsKind))
	assert.False(t, isStepEngine(&Kind{Name: "command", Engine: &CommandEngine{}}))
	assert.False(t, isStepEngine(nil))
}

func TestDryRunSkipMessage(t *testing.T) {
	assert.Equal(t, "Step preview (not executed): build (type shell)", dryRunSkipMessage(&schema.WorkflowStep{Name: "build"}))
	assert.Equal(t, "Step preview (not executed): sync (type atmos)", dryRunSkipMessage(&schema.WorkflowStep{Name: "sync", Type: "atmos"}))
}

func TestRunHookStepDryRun(t *testing.T) {
	images := []string{"registry.example.com/app:1"}
	tests := []struct {
		name         string
		stepType     string
		dryRun       bool
		imageExists  bool
		wantExecuted int
		wantProbed   bool
		wantState    bool
	}{
		{name: "native step runs in dry-run mode without recording success", stepType: "container", dryRun: true, wantExecuted: 1, wantProbed: true},
		{name: "native step records success on a normal run", stepType: "container", wantExecuted: 1, wantProbed: true, wantState: true},
		{name: "step without a dry-run mode is not executed", stepType: "shell", dryRun: true, wantProbed: true},
		{name: "step without a dry-run mode runs on a normal run", stepType: "shell", wantExecuted: 1, wantProbed: true, wantState: true},
		{name: "a step whose image exists is still reported as skipped", stepType: "container", dryRun: true, imageExists: true, wantProbed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &stepAuthScript{env: []string{"DOCKER_CONFIG=/identity"}}
			installStepAuthMock(t, fake, nil)
			prober := &imageProbe{exists: tt.imageExists}
			step := &schema.WorkflowStep{Name: "build", Type: tt.stepType, Artifacts: &schema.Artifacts{Images: images}}
			run, _, stateDir := newHookStepRun(t, prober, step)
			run.ctx.DryRun = tt.dryRun

			executed := 0
			_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
				executed++
				return runnerstep.NewStepResult("ok"), nil
			})
			require.NoError(t, err)
			assert.Equal(t, tt.wantExecuted, executed)
			assert.Equal(t, tt.wantProbed, len(prober.images) > 0, "the freshness decision runs in a dry run too")
			if tt.wantState {
				assert.Positive(t, stateFileCount(t, stateDir), "success is recorded")
			} else {
				assert.Zero(t, stateFileCount(t, stateDir), "nothing is recorded")
			}
		})
	}
}

func TestRunHookStepDryRunSkipsWithoutAuthenticating(t *testing.T) {
	fake := &stepAuthScript{env: []string{"DOCKER_CONFIG=/identity"}}
	built := installStepAuthMock(t, fake, nil)
	step := &schema.WorkflowStep{Name: "sync", Type: "shell", Identity: "dev"}
	run, _, _ := newHookStepRun(t, &imageProbe{}, step)
	run.ctx.DryRun = true

	executed := 0
	_, err := runHookStep(run, func(context.Context) (*runnerstep.StepResult, error) {
		executed++
		return runnerstep.NewStepResult("ok"), nil
	})
	require.NoError(t, err)
	assert.Zero(t, executed)
	assert.Zero(t, *built, "a step that is not executed never authenticates")
}

func TestSkippedImagesMessage(t *testing.T) {
	tests := []struct {
		name string
		step *schema.WorkflowStep
		want string
	}{
		{
			name: "one image",
			step: &schema.WorkflowStep{Name: "build", Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}}},
			want: `Skipped step "build": image already published (registry.example.com/app:1)`,
		},
		{
			name: "several images are joined",
			step: &schema.WorkflowStep{Name: "build", Artifacts: &schema.Artifacts{Images: []string{"r/a:1", "r/b:2"}}},
			want: `Skipped step "build": image already published (r/a:1, r/b:2)`,
		},
		{name: "no artifacts", step: &schema.WorkflowStep{Name: "build"}, want: ""},
		{name: "artifacts without images", step: &schema.WorkflowStep{Name: "build", Artifacts: &schema.Artifacts{}}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, skippedImagesMessage(tt.step))
		})
	}
}
