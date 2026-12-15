package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestMergeComponentConfigurations_GlobalAuthWithStackLayerForEveryComponentType checks that the atmos.yaml
// auth config is merged under the auth section of every component type, not only Terraform, so
// `describe component` shows the same identities for a Helmfile or Packer component as for a
// Terraform one. The component's own auth still overrides the global config.
func TestMergeComponentConfigurations_GlobalAuthWithStackLayerForEveryComponentType(t *testing.T) {
	componentTypes := []string{
		cfg.TerraformComponentType,
		cfg.HelmfileComponentType,
		cfg.PackerComponentType,
		cfg.AnsibleComponentType,
	}
	for _, componentType := range componentTypes {
		t.Run(componentType, func(t *testing.T) {
			atmosCfg := &schema.AtmosConfiguration{}
			opts := ComponentProcessorOptions{
				ComponentType: componentType,
				Component:     "app",
				AtmosConfig:   atmosCfg,
				AtmosGlobalAuthMap: map[string]any{
					"identities": map[string]any{
						"global-admin": map[string]any{"kind": "aws/permission-set", "default": true},
					},
				},
				// A stack-level identity, as before.
				GlobalAuth: map[string]any{
					"identities": map[string]any{
						"stack-reader": map[string]any{"kind": "aws/assume-role"},
					},
				},
			}
			res := minimalComponentResult()
			res.ComponentAuth = map[string]any{
				"identities": map[string]any{
					"component-deployer": map[string]any{"kind": "aws/assume-role", "default": true},
				},
			}

			comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
			require.NoError(t, err)

			authSection, ok := comp[cfg.AuthSectionName].(map[string]any)
			require.True(t, ok)
			identities, ok := authSection["identities"].(map[string]any)
			require.True(t, ok)
			require.Contains(t, identities, "global-admin", "atmos.yaml identities are merged in")
			require.Contains(t, identities, "stack-reader", "stack identities are kept")
			require.Contains(t, identities, "component-deployer", "component identities are kept")

			// The component's default supersedes the atmos.yaml default.
			globalAdmin, ok := identities["global-admin"].(map[string]any)
			require.True(t, ok)
			assert.NotEqual(t, true, globalAdmin["default"], "the component default supersedes the global one")
			deployer, ok := identities["component-deployer"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, true, deployer["default"])
		})
	}
}

// TestMergeComponentConfigurations_NoGlobalAuthHelmfile is the negative path: without atmos.yaml auth the
// auth section holds only the stack and component config.
func TestMergeComponentConfigurations_NoGlobalAuthHelmfile(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{
		ComponentType:      cfg.HelmfileComponentType,
		Component:          "app",
		AtmosConfig:        atmosCfg,
		AtmosGlobalAuthMap: map[string]any{},
	}
	res := minimalComponentResult()
	res.ComponentAuth = map[string]any{"identities": map[string]any{"only": map[string]any{"kind": "aws/assume-role"}}}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, res)
	require.NoError(t, err)

	authSection, ok := comp[cfg.AuthSectionName].(map[string]any)
	require.True(t, ok)
	identities, ok := authSection["identities"].(map[string]any)
	require.True(t, ok)
	assert.Len(t, identities, 1)
	assert.Contains(t, identities, "only")
}
