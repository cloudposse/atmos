package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestHCLManifestImportsAndNamedStacks(t *testing.T) {
	root, err := filepath.Abs("testdata/native-hcl")
	require.NoError(t, err)
	config := &schema.AtmosConfiguration{}
	result, err := ProcessYAMLConfigFileWithOptions(config, root, filepath.Join(root, "prod.atmos.hcl"), StackLoadOptions{})
	require.NoError(t, err)
	mock := result.DeepMergedConfig["components"].(map[string]any)["terraform"].(map[string]any)["mock"].(map[string]any)
	require.Equal(t, map[string]any{"foo": "prod foo", "bar": "hcl settings bar", "baz": "prod baz"}, mock["vars"])

	// The compound suffix is stripped from the default stack name.
	_, unnamed, _, _, err := ProcessYAMLConfigFiles(config, root, "", "", "", "", []string{filepath.Join(root, "prod.atmos.hcl")}, false, false, false)
	require.NoError(t, err)
	require.Contains(t, unnamed, "prod")

	// A YAML consumer resolves the same native HCL catalog through the shared resolver.
	path := filepath.Join(t.TempDir(), "stack.yaml")
	require.NoError(t, os.WriteFile(path, []byte("import: [catalog/settings.atmos.hcl]"), 0o600))
	result, err = ProcessYAMLConfigFileWithOptions(config, root, path, StackLoadOptions{})
	require.NoError(t, err)
	require.Contains(t, result.DeepMergedConfig["components"].(map[string]any)["terraform"], "mock")

	list, stacks, _, _, err := ProcessYAMLConfigFiles(config, root, "", "", "", "", []string{filepath.Join(root, "environments.atmos.hcl")}, false, false, false)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, name := range []string{"dev-stack", "staging-stack"} {
		require.Equal(t, name, stacks["environments#"+name].(map[string]any)["name"])
	}
}
