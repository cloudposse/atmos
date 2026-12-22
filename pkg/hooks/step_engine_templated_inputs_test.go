package hooks

import (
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

// A hook step's inputs.sources renders with the hook template data like every other step field,
// so the checksum tracks the file the template selects.
func TestStepsHookTemplatedInputsSources(t *testing.T) {
	handler := &stepCountHandler{BaseHandler: runnerstep.NewBaseHandler("count-templated-inputs-test", runnerstep.CategoryCommand, false), runs: map[string]int{}}
	ctx, componentDir := newStepCountContext(t, handler)
	selected := filepath.Join(componentDir, "api.lock")
	unselected := filepath.Join(componentDir, "web.lock")
	require.NoError(t, os.WriteFile(selected, []byte("v1"), 0o600))
	require.NoError(t, os.WriteFile(unselected, []byte("v1"), 0o600))
	ctx.Hook = &Hook{Kind: stepsKindName, Env: map[string]string{"TARGET": "api"}, With: []any{
		map[string]any{
			"name": "install", "type": "count-templated-inputs-test",
			"inputs": map[string]any{"sources": []any{"{{ .env.TARGET }}.lock"}},
		},
	}}
	run := func() {
		_, err := stepsEngine{}.Run(ctx)
		require.NoError(t, err)
	}

	run()
	assert.Equal(t, 1, handler.runs["install"], "first run executes")
	run()
	assert.Equal(t, 1, handler.runs["install"], "unchanged selected source skips")
	require.NoError(t, os.WriteFile(unselected, []byte("v2"), 0o600))
	run()
	assert.Equal(t, 1, handler.runs["install"], "editing an unselected file still skips")
	require.NoError(t, os.WriteFile(selected, []byte("v2"), 0o600))
	run()
	assert.Equal(t, 2, handler.runs["install"], "editing the selected file reruns the step")
}

// Template text that is still present when the freshness check runs (the step models a payload
// whose render left template text behind) fails the step instead of being globbed as a literal
// pattern.
func TestHookStepPolicyLeftoverTemplateInSourcesFails(t *testing.T) {
	handler := &stepCountHandler{BaseHandler: runnerstep.NewBaseHandler("count-leftover-inputs-test", runnerstep.CategoryCommand, false), runs: map[string]int{}}
	ctx, componentDir := newStepCountContext(t, handler)
	ctx.Hook = &Hook{Kind: stepsKindName}
	step := &schema.WorkflowStep{
		Name:             "install",
		WorkingDirectory: componentDir,
		Inputs:           &schema.Inputs{Sources: []string{"{{ .x }}.lock"}},
	}

	runs, err := newHookStepPolicy(ctx).shouldRun(context.Background(), ctx, step, 0, nil)
	require.Error(t, err)
	assert.False(t, runs)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
	assert.Contains(t, err.Error(), `step "install"`)
}
