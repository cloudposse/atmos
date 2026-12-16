package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestFoldRootOverrides_UsesTheOverrideListMergeStrategy verifies that the list merge strategy the component's
// own overrides or the root-level overrides declare decides how their lists fold, with the component's settings
// and then the global strategy as the fallbacks.
func TestFoldRootOverrides_UsesTheOverrideListMergeStrategy(t *testing.T) {
	replace := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "replace"}}
	appendSettings := map[string]any{"list_merge_strategy": "append"}
	tests := []struct {
		name string
		own  map[string]any
		root map[string]any
		want []any
	}{
		{
			name: "own override settings",
			own:  map[string]any{"settings": appendSettings, "vars": map[string]any{"items": []any{"own"}}},
			root: map[string]any{"vars": map[string]any{"items": []any{"root"}}},
			want: []any{"own", "root"},
		},
		{
			name: "root override settings",
			own:  map[string]any{"vars": map[string]any{"items": []any{"own"}}},
			root: map[string]any{"settings": appendSettings, "vars": map[string]any{"items": []any{"root"}}},
			want: []any{"own", "root"},
		},
		{
			name: "global strategy is the fallback",
			own:  map[string]any{"vars": map[string]any{"items": []any{"own"}}},
			root: map[string]any{"vars": map[string]any{"items": []any{"root"}}},
			want: []any{"root"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			records, err := encodeRootOverrides(rootOverridesDeclaration("", "root.yaml", tc.root))
			require.NoError(t, err)
			component := map[string]any{"overrides": tc.own, rootOverridesKey: records}
			require.NoError(t, foldRootOverridesIntoComponent(replace, component))
			overrides := component["overrides"].(map[string]any)
			assert.Equal(t, tc.want, overrides["vars"].(map[string]any)["items"])
		})
	}
}

// TestRootOverridesReachLaterImportsOnce verifies that a manifest hands its importer only its own root-level
// overrides, so a later import does not receive the importer's overrides a second time through the earlier
// import.
func TestRootOverridesReachLaterImportsOnce(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"root.yaml": "import: [a, b]\noverrides:\n  vars: {items: [root]}\n",
		"a.yaml":    "components:\n  container:\n    first:\n      vars: {items: [a]}\n",
		"b.yaml":    "components:\n  container:\n    second:\n      vars: {items: [b]}\n",
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	config := &schema.AtmosConfiguration{
		StacksBaseAbsolutePath: dir,
		Settings:               schema.AtmosSettings{ListMergeStrategy: "append"},
	}
	loaded, err := ProcessYAMLConfigFileWithOptions(config, dir, filepath.Join(dir, "root.yaml"), StackLoadOptions{SkipTemplates: true})
	require.NoError(t, err)

	result, _, err := ProcessStackConfig(config, "/s", "/t", "/h", "/p", "/a", "dev.yaml", loaded.DeepMergedConfig, false, false, "",
		map[string]map[string][]string{}, map[string]map[string]any{}, false)
	require.NoError(t, err)

	containers := result["components"].(map[string]any)["container"].(map[string]any)
	assert.Equal(t, []any{"a", "root"}, containers["first"].(map[string]any)["vars"].(map[string]any)["items"])
	assert.Equal(t, []any{"b", "root"}, containers["second"].(map[string]any)["vars"].(map[string]any)["items"])
}
