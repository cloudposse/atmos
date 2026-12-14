package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// processHelmfileHooksStack runs ProcessStackConfig on a stack with one Helmfile component.
func processHelmfileHooksStack(t *testing.T, config map[string]any) (map[string]any, error) {
	t.Helper()

	result, _, err := ProcessStackConfig(
		&schema.AtmosConfiguration{},
		"/test/stacks",
		"/test/terraform",
		"/test/helmfile",
		"/test/packer",
		"/test/ansible",
		"test-stack.yaml",
		config,
		false,
		false,
		"",
		map[string]map[string][]string{},
		map[string]map[string]any{},
		false,
	)
	return result, err
}

// helmfileComponentHooks returns the merged hooks of the "echo" Helmfile component.
func helmfileComponentHooks(t *testing.T, result map[string]any) map[string]any {
	t.Helper()

	components, ok := result[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok, "result must contain a components section")
	helmfile, ok := components[cfg.HelmfileComponentType].(map[string]any)
	require.True(t, ok, "result must contain helmfile components")
	echo, ok := helmfile["echo"].(map[string]any)
	require.True(t, ok, "echo component must exist")
	hooks, ok := echo[cfg.HooksSectionName].(map[string]any)
	require.True(t, ok, "echo component must have a hooks section, got: %v", echo[cfg.HooksSectionName])
	return hooks
}

// TestProcessStackConfig_HelmfileInheritsGlobalAndTypeHooks verifies that root-level
// `hooks:` and type-level `helmfile.hooks:` reach Helmfile components, with the
// component's own hooks taking precedence on the same key.
func TestProcessStackConfig_HelmfileInheritsGlobalAndTypeHooks(t *testing.T) {
	config := map[string]any{
		cfg.HooksSectionName: map[string]any{
			"global-notify": map[string]any{"events": []any{"after-helmfile-apply"}, "command": "echo global"},
			"shared":        map[string]any{"command": "echo from-global"},
		},
		cfg.HelmfileSectionName: map[string]any{
			cfg.HooksSectionName: map[string]any{
				"type-notify": map[string]any{"events": []any{"before-helmfile-apply"}, "command": "echo type"},
				"shared":      map[string]any{"command": "echo from-type"},
			},
		},
		cfg.ComponentsSectionName: map[string]any{
			cfg.HelmfileComponentType: map[string]any{
				"echo": map[string]any{
					cfg.HooksSectionName: map[string]any{
						"own": map[string]any{"command": "echo own"},
					},
				},
			},
		},
	}

	result, err := processHelmfileHooksStack(t, config)
	require.NoError(t, err)

	hooks := helmfileComponentHooks(t, result)
	assert.Contains(t, hooks, "global-notify", "root-level hooks must reach Helmfile components")
	assert.Contains(t, hooks, "type-notify", "helmfile.hooks must reach Helmfile components")
	assert.Contains(t, hooks, "own", "component hooks must be kept")

	shared, ok := hooks["shared"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "echo from-type", shared["command"], "helmfile.hooks must override root-level hooks")
}

// TestProcessStackConfig_HelmfileHooksNotLeakedFromOtherTypes verifies that hooks set
// for another component type do not reach Helmfile components.
func TestProcessStackConfig_HelmfileHooksNotLeakedFromOtherTypes(t *testing.T) {
	config := map[string]any{
		cfg.TerraformSectionName: map[string]any{
			cfg.HooksSectionName: map[string]any{
				"terraform-only": map[string]any{"command": "echo terraform"},
			},
		},
		cfg.ComponentsSectionName: map[string]any{
			cfg.HelmfileComponentType: map[string]any{
				"echo": map[string]any{
					cfg.HooksSectionName: map[string]any{
						"own": map[string]any{"command": "echo own"},
					},
				},
			},
		},
	}

	result, err := processHelmfileHooksStack(t, config)
	require.NoError(t, err)

	hooks := helmfileComponentHooks(t, result)
	assert.NotContains(t, hooks, "terraform-only")
	assert.Contains(t, hooks, "own")
}

// TestProcessStackConfig_HelmfileHooksInvalidType verifies that a non-map
// `helmfile.hooks` section is rejected.
func TestProcessStackConfig_HelmfileHooksInvalidType(t *testing.T) {
	config := map[string]any{
		cfg.HelmfileSectionName: map[string]any{
			cfg.HooksSectionName: "not-a-map",
		},
		cfg.ComponentsSectionName: map[string]any{
			cfg.HelmfileComponentType: map[string]any{
				"echo": map[string]any{},
			},
		},
	}

	_, err := processHelmfileHooksStack(t, config)
	require.ErrorIs(t, err, errUtils.ErrInvalidHooksSection)
}
