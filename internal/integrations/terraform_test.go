package integrations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Live descriptions must propagate the first error; deleted and dependent
// descriptions still include each name that could be resolved.
func TestTerraformNames(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		ComponentSection: map[string]any{},
		ComponentSettingsSection: map[string]any{
			"atlantis": map[string]any{"project_template": map[string]any{"name": "dev-app"}},
		},
	}
	names := TerraformNames{Spacelift: func(*schema.AtmosConfiguration, schema.ConfigAndStacksInfo) (string, error) {
		return "", assert.AnError
	}}

	require.ErrorIs(t, names.SetComponent(config, info), assert.AnError)
	require.Empty(t, info.ComponentSection)
	var affected schema.Affected
	require.ErrorIs(t, names.SetAffected(config, info, &affected), assert.AnError)
	require.Empty(t, affected.AtlantisProject)
	names.SetDeleted(config, info, &affected)
	require.Equal(t, "dev-app", affected.AtlantisProject)
	var dependent schema.Dependent
	names.SetDependent(config, info, &dependent)
	require.Equal(t, "dev-app", dependent.AtlantisProject)

	names.Spacelift = func(*schema.AtmosConfiguration, schema.ConfigAndStacksInfo) (string, error) { return "dev-stack", nil }
	require.NoError(t, names.SetComponent(config, info))
	require.Equal(t, map[string]any{"spacelift_stack": "dev-stack", "atlantis_project": "dev-app"}, info.ComponentSection)
	info.ComponentSettingsSection["atlantis"] = map[string]any{"project_template": map[string]any{"delete_source_branch_on_merge": "invalid"}}
	require.ErrorContains(t, names.SetAffected(config, info, &affected), "delete_source_branch_on_merge")
	require.Equal(t, "dev-stack", affected.SpaceliftStack)
	names.SetDependent(config, info, &dependent)
	require.Equal(t, "dev-stack", dependent.SpaceliftStack)
	require.Equal(t, "dev-app", dependent.AtlantisProject)
}
