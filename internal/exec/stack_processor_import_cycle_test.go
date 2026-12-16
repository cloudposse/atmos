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

// writeImportCycleFixture writes each manifest under dir and returns the root manifest's path.
func writeImportCycleFixture(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name)+".yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return filepath.Join(dir, "root.yaml")
}

// TestProcessYAMLConfigFile_ImportCycle verifies that an import chain that returns to a manifest
// already being processed fails with a cycle error instead of recursing without end.
func TestProcessYAMLConfigFile_ImportCycle(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantChain []string
	}{
		{
			name: "two manifests import each other",
			files: map[string]string{
				"root":  "import: [a]\n",
				"a":     "import: [b]\nvars: {a: 1}\n",
				"b":     "import: [a]\nvars: {b: 1}\n",
				"other": "vars: {other: 1}\n",
			},
			wantChain: []string{"root.yaml", "a.yaml", "b.yaml", "a.yaml"},
		},
		{
			name: "import returns to the root manifest",
			files: map[string]string{
				"root":           "import: [catalog/child]\n",
				"catalog/child":  "import: [catalog/nested]\n",
				"catalog/nested": "import: [root]\n",
			},
			wantChain: []string{"root.yaml", "catalog/child.yaml", "catalog/nested.yaml", "root.yaml"},
		},
		{
			name: "glob import matches an ancestor",
			files: map[string]string{
				"root":        "import: [mixins/a]\n",
				"mixins/a":    "import: ['mixins/*']\n",
				"mixins/zeta": "vars: {zeta: 1}\n",
			},
			wantChain: []string{"root.yaml", "mixins/a.yaml"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root := writeImportCycleFixture(t, dir, tc.files)
			config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir}

			_, err := ProcessYAMLConfigFileWithOptions(config, dir, root, StackLoadOptions{SkipTemplates: true})

			require.Error(t, err)
			assert.ErrorIs(t, err, errUtils.ErrStackImportCycle)
			for _, file := range tc.wantChain {
				assert.Contains(t, err.Error(), file)
			}
		})
	}
}

// TestProcessYAMLConfigFile_RepeatedImportIsNotACycle verifies that importing the same manifest from
// several places (a diamond, or twice in a row) is still allowed: only an import of an ancestor is a cycle.
func TestProcessYAMLConfigFile_RepeatedImportIsNotACycle(t *testing.T) {
	dir := t.TempDir()
	root := writeImportCycleFixture(t, dir, map[string]string{
		"root":   "import: [left, right, shared]\n",
		"left":   "import: [shared]\nvars: {left: 1}\n",
		"right":  "import: [shared]\nvars: {right: 1}\n",
		"shared": "vars: {shared: 1}\n",
	})
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir}

	result, err := ProcessYAMLConfigFileWithOptions(config, dir, root, StackLoadOptions{SkipTemplates: true})

	require.NoError(t, err)
	vars, ok := result.DeepMergedConfig["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"left": 1, "right": 1, "shared": 1}, vars)
}

// TestProcessYAMLConfigFile_ImportCycleThroughSymlink verifies that a manifest reached again through a
// directory symlink is recognized as the same manifest, so the cycle is reported instead of growing the
// path with every import until the operating system rejects it.
func TestProcessYAMLConfigFile_ImportCycleThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	root := writeImportCycleFixture(t, dir, map[string]string{
		"root": "import: [a]\n",
		"a":    "import: [loop/b]\nvars: {a: 1}\n",
		"b":    "import: [loop/a]\nvars: {b: 1}\n",
	})
	if err := os.Symlink(dir, filepath.Join(dir, "loop")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir}

	_, err := ProcessYAMLConfigFileWithOptions(config, dir, root, StackLoadOptions{SkipTemplates: true})

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrStackImportCycle)
}

// TestProcessYAMLConfigFile_ImportCycleChainIsTheActiveAncestry verifies that, with provenance tracking, the
// reported chain lists only the manifests that lead to the repeated one, not an earlier sibling import that
// provenance records in the importer's history.
func TestProcessYAMLConfigFile_ImportCycleChainIsTheActiveAncestry(t *testing.T) {
	dir := t.TempDir()
	root := writeImportCycleFixture(t, dir, map[string]string{
		"root":    "import: [earlier, a]\n",
		"earlier": "vars: {earlier: 1}\n",
		"a":       "import: [b]\n",
		"b":       "import: [a]\n",
	})
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir, TrackProvenance: true}

	_, err := ProcessYAMLConfigFileWithOptions(config, dir, root, StackLoadOptions{SkipTemplates: true})

	require.ErrorIs(t, err, errUtils.ErrStackImportCycle)
	assert.Contains(t, err.Error(), "root.yaml -> a.yaml -> b.yaml -> a.yaml")
	assert.NotContains(t, err.Error(), "earlier")
}
