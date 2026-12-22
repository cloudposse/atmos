package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/dependency"
	"github.com/cloudposse/atmos/pkg/stack/lifecycle"
)

// Packer lives in the root package, outside the command providers loaded by cmd/stack tests.
func TestDeployOnlyComponentHandlers(t *testing.T) {
	for kind, verb := range map[string]string{"ansible": "playbook", "packer": "build"} {
		t.Run(kind, func(t *testing.T) {
			handler, ok := lifecycle.DefaultRegistry.Lookup(kind, lifecycle.Deploy)
			require.True(t, ok)
			assert.True(t, handler.AllowCustomOverride)
			args, err := handler.Arguments(&dependency.Node{Stack: "dev", Component: "app"})
			require.NoError(t, err)
			assert.Equal(t, []string{kind, verb, "--stack=dev", "app"}, args)
			cmd, rest, err := RootCmd.Find(handler.Path)
			require.NoError(t, err)
			require.Empty(t, rest)
			assert.True(t, cmd.Runnable())
			for _, event := range []lifecycle.Event{lifecycle.Destroy, lifecycle.PlanEvent, lifecycle.Test, lifecycle.Build, lifecycle.Validate} {
				_, ok := lifecycle.DefaultRegistry.Lookup(kind, event)
				assert.False(t, ok, "unexpected %s handler", event)
			}
		})
	}
}

func TestDeployAnsibleWithPackerDependency(t *testing.T) {
	stacks := map[string]any{"dev": map[string]any{"components": map[string]any{
		"packer": map[string]any{"image": map[string]any{}},
		"ansible": map[string]any{"configure": map[string]any{
			"dependencies": map[string]any{"components": []any{
				map[string]any{"kind": "packer", "component": "image"},
			}},
		}},
	}}}
	selection := &lifecycle.Selection{Operation: lifecycle.Deploy, Stack: "dev", Components: []string{"configure"}}
	handlers := lifecycle.DefaultRegistry.Handlers(lifecycle.Deploy)
	plan, err := lifecycle.BuildPlan(stacks, handlers, selection, "{{")
	require.NoError(t, err)
	require.Len(t, plan.Commands, 1)
	assert.Contains(t, plan.Commands, lifecycle.NodeID("ansible", "dev", "configure"))

	selection.Dependencies = -1
	plan, err = lifecycle.BuildPlan(stacks, handlers, selection, "{{")
	require.NoError(t, err)
	order, err := plan.Graph.TopologicalSort()
	require.NoError(t, err)
	require.Len(t, order, 2)
	assert.Equal(t, "packer/dev/image", lifecycle.Label(&order[0]))
	assert.Equal(t, "ansible/dev/configure", lifecycle.Label(&order[1]))
}
