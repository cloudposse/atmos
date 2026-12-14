package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// globalOverridesFiles is a stack whose root-level overrides must reach components of every type
// defined in the manifest and in its imports, with helm.overrides taking precedence for Helm.
var globalOverridesFiles = map[string]string{
	"root": `import: [catalog/apps]
overrides:
  vars: {team: platform, tier: root}
helm:
  overrides:
    vars: {tier: helm}
components:
  kubernetes:
    inline-manifests:
      vars: {name: inline}
`,
	"catalog/apps": `components:
  helm:
    chart:
      overrides:
        vars: {own: kept, team: component}
  kubernetes:
    manifests: {vars: {}}
  packer:
    image: {vars: {}}
  terraform:
    vpc: {vars: {}}
`,
}

func loadGlobalOverridesStack(t *testing.T, edition string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	for name, content := range globalOverridesFiles {
		path := filepath.Join(dir, filepath.FromSlash(name)+".yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir, Edition: edition}
	result, err := ProcessYAMLConfigFileWithOptions(config, dir, filepath.Join(dir, "root.yaml"), StackLoadOptions{SkipTemplates: true})
	require.NoError(t, err)
	components, ok := result.DeepMergedConfig["components"].(map[string]any)
	require.True(t, ok)
	return components
}

func componentOverrideVars(t *testing.T, components map[string]any, componentType, name string) map[string]any {
	t.Helper()
	typeComponents, ok := components[componentType].(map[string]any)
	require.True(t, ok, componentType)
	component, ok := typeComponents[name].(map[string]any)
	require.True(t, ok, name)
	overrides, _ := component["overrides"].(map[string]any)
	vars, _ := overrides["vars"].(map[string]any)
	if vars == nil {
		return map[string]any{}
	}
	return vars
}

// TestGlobalOverridesReachEveryComponentType verifies that root-level overrides apply to the
// components of every type, not only Terraform and Helmfile.
func TestGlobalOverridesReachEveryComponentType(t *testing.T) {
	tests := []struct {
		name    string
		edition string
		want    map[[2]string]map[string]any
	}{
		{
			name: "root overrides reach every component type",
			want: map[[2]string]map[string]any{
				// helm.overrides wins over the root overrides; the component's own overrides stay below both.
				{"helm", "chart"}:                  {"own": "kept", "team": "platform", "tier": "helm"},
				{"kubernetes", "manifests"}:        {"team": "platform", "tier": "root"},
				{"kubernetes", "inline-manifests"}: {"team": "platform", "tier": "root"},
				{"packer", "image"}:                {"team": "platform", "tier": "root"},
				{"terraform", "vpc"}:               {"team": "platform", "tier": "root"},
			},
		},
		{
			name:    "earlier editions apply root overrides to Terraform and Helmfile only",
			edition: "2026-12-01",
			want: map[[2]string]map[string]any{
				{"helm", "chart"}:                  {"own": "kept", "team": "component", "tier": "helm"},
				{"kubernetes", "manifests"}:        {},
				{"kubernetes", "inline-manifests"}: {},
				{"packer", "image"}:                {},
				{"terraform", "vpc"}:               {"team": "platform", "tier": "root"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			components := loadGlobalOverridesStack(t, tc.edition)
			for key, want := range tc.want {
				assert.Equal(t, want, componentOverrideVars(t, components, key[0], key[1]), "%s/%s", key[0], key[1])
			}
		})
	}
}

func TestApplyGlobalOverridesToOtherTypes_Errors(t *testing.T) {
	overrides := map[string]any{"vars": map[string]any{"a": 1}}

	t.Run("invalid component overrides", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{"kubernetes": map[string]any{"app": map[string]any{"overrides": "bad"}}}}
		err := applyGlobalOverridesToOtherTypes(&schema.AtmosConfiguration{}, stack, overrides, "deploy/dev.yaml")
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentOverrides)
	})

	t.Run("invalid edition pin", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{}}
		err := applyGlobalOverridesToOtherTypes(&schema.AtmosConfiguration{Edition: "not-a-date"}, stack, overrides, "deploy/dev.yaml")
		require.Error(t, err)
	})

	t.Run("non-map sections are skipped", func(t *testing.T) {
		stack := map[string]any{"components": map[string]any{"kubernetes": "bad", "packer": map[string]any{"image": "bad"}}}
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, stack, overrides, "deploy/dev.yaml"))
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, map[string]any{}, overrides, "deploy/dev.yaml"))
		require.NoError(t, applyGlobalOverridesToOtherTypes(nil, stack, nil, "deploy/dev.yaml"))
	})
}
