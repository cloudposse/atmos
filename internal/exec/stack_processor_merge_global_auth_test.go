package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestMergeComponentConfigurations_GlobalAuthForEveryComponentType verifies that the `auth` section of
// atmos.yaml is merged into the component auth of every component type, so `describe component` shows the
// identities and providers that authentication uses at runtime, and that the component's own auth still wins.
func TestMergeComponentConfigurations_GlobalAuthForEveryComponentType(t *testing.T) {
	componentTypes := []string{
		cfg.TerraformComponentType,
		cfg.HelmfileComponentType,
		cfg.HelmComponentType,
		cfg.KubernetesComponentType,
		cfg.PackerComponentType,
	}

	for _, componentType := range componentTypes {
		t.Run(componentType, func(t *testing.T) {
			atmosCfg := &schema.AtmosConfiguration{}
			globalAuth := map[string]any{
				"providers": map[string]any{
					"sso": map[string]any{"kind": "aws/iam-identity-center", "region": "us-east-1"},
				},
				"identities": map[string]any{
					"platform": map[string]any{"kind": "aws/permission-set", "default": true},
				},
			}
			opts := ComponentProcessorOptions{
				ComponentType:      componentType,
				Component:          "app",
				AtmosConfig:        atmosCfg,
				AtmosGlobalAuthMap: globalAuth,
			}
			result := minimalComponentResult()
			result.ComponentAuth = map[string]any{
				"identities": map[string]any{
					"cluster-admin": map[string]any{"kind": "aws/assume-role", "default": true},
				},
			}

			comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
			require.NoError(t, err)

			authSection, ok := comp[cfg.AuthSectionName].(map[string]any)
			require.True(t, ok, "auth section must be a map")
			providers, ok := authSection["providers"].(map[string]any)
			require.True(t, ok, "global providers must be merged into the component auth")
			assert.Contains(t, providers, "sso")

			identities, ok := authSection["identities"].(map[string]any)
			require.True(t, ok)
			require.Contains(t, identities, "platform", "global identities must be merged into the component auth")
			require.Contains(t, identities, "cluster-admin", "component identities must be kept")

			// The component-level default supersedes the global default.
			assert.Equal(t, true, identities["cluster-admin"].(map[string]any)["default"])
			assert.NotEqual(t, true, identities["platform"].(map[string]any)["default"])

			// The global configuration is not modified by the merge.
			assert.Equal(t, true, globalAuth["identities"].(map[string]any)["platform"].(map[string]any)["default"])
		})
	}
}

// TestMergeComponentConfigurations_NoGlobalAuth verifies that a project without a global `auth` section keeps
// exactly the component's auth.
func TestMergeComponentConfigurations_NoGlobalAuth(t *testing.T) {
	atmosCfg := &schema.AtmosConfiguration{}
	opts := ComponentProcessorOptions{ComponentType: cfg.HelmComponentType, Component: "app", AtmosConfig: atmosCfg}
	result := minimalComponentResult()
	result.ComponentAuth = map[string]any{"identities": map[string]any{"cluster-admin": map[string]any{"kind": "aws/assume-role"}}}

	comp, _, err := mergeComponentConfigurations(atmosCfg, &opts, result)
	require.NoError(t, err)
	assert.Equal(t, result.ComponentAuth, comp[cfg.AuthSectionName])
}
