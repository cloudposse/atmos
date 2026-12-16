package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// overridesScopeFiles is a stack that imports two team manifests. Team A imports an overrides-only
// manifest before one of its catalog components and also defines a component inline.
var overridesScopeFiles = map[string]string{
	"root":                "import: [teams/a, teams/b]\ncomponents:\n  terraform:\n    root-inline: {vars: {}}\n",
	"teams/a":             "import: [catalog/a-overrides, catalog/c-a]\nterraform:\n  overrides:\n    vars: {team: a}\ncomponents:\n  terraform:\n    a-inline: {vars: {}}\n",
	"teams/b":             "import: [catalog/c-b]\n",
	"catalog/a-overrides": "terraform:\n  overrides:\n    vars: {imported: a-overrides}\n",
	"catalog/c-a":         "components:\n  terraform:\n    c-a: {vars: {}}\n",
	"catalog/c-b":         "components:\n  terraform:\n    c-b: {vars: {}}\n",
}

func loadOverridesScopeStack(t *testing.T, edition string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	for name, content := range overridesScopeFiles {
		path := filepath.Join(dir, filepath.FromSlash(name)+".yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir, Edition: edition}
	result, err := ProcessYAMLConfigFileWithOptions(config, dir, filepath.Join(dir, "root.yaml"), StackLoadOptions{SkipTemplates: true})
	require.NoError(t, err)
	components, ok := result.DeepMergedConfig["components"].(map[string]any)
	require.True(t, ok)
	terraform, ok := components["terraform"].(map[string]any)
	require.True(t, ok)
	return terraform
}

func overrideVars(t *testing.T, terraform map[string]any, component string) map[string]any {
	t.Helper()
	section, ok := terraform[component].(map[string]any)
	require.True(t, ok, "component %s", component)
	overrides, _ := section["overrides"].(map[string]any)
	vars, _ := overrides["vars"].(map[string]any)
	if vars == nil {
		return map[string]any{}
	}
	return vars
}

// TestOverridesImportScope verifies where the overrides of an imported manifest apply.
func TestOverridesImportScope(t *testing.T) {
	tests := []struct {
		name    string
		edition string
		want    map[string]map[string]any
	}{
		{
			name: "import overrides stay inside the importing manifest",
			want: map[string]map[string]any{
				// An overrides manifest applies to the manifests imported after it, and the team's
				// own overrides apply to everything the team imports.
				"c-a": {"imported": "a-overrides", "team": "a"},
				// The team's inline components get the team's overrides, not its imports' overrides.
				"a-inline": {"team": "a"},
				// The next team's manifest still follows the documented import order rule for the
				// team's own overrides, but not for the overrides the team imported.
				"c-b": {"team": "a"},
				// The root manifest's inline component gets no overrides from its imports.
				"root-inline": {},
			},
		},
		{
			name:    "earlier editions return import overrides up the import chain",
			edition: "2026-12-01",
			want: map[string]map[string]any{
				"c-a":         {"imported": "a-overrides", "team": "a"},
				"a-inline":    {"imported": "a-overrides", "team": "a"},
				"c-b":         {"imported": "a-overrides", "team": "a"},
				"root-inline": {"imported": "a-overrides", "team": "a"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			terraform := loadOverridesScopeStack(t, tc.edition)
			for component, want := range tc.want {
				assert.Equal(t, want, overrideVars(t, terraform, component), "component %s", component)
			}
		})
	}
}

func TestOverridesImportScope_InvalidEditionPin(t *testing.T) {
	_, err := newImportOverridesScope(&schema.AtmosConfiguration{Edition: "not-a-date"}, nil, nil, nil)
	require.Error(t, err)

	scope, err := newImportOverridesScope(nil, map[string]any{"a": 1}, nil, nil)
	require.NoError(t, err)
	assert.True(t, scope.scoped)
	assert.Equal(t, map[string]any{"a": 1}, scope.forInlineComponents(scope.terraform, map[string]any{"b": 2}))
	assert.Equal(t, map[string]any{}, scope.forImporter(map[string]any{"b": 2}))
}
