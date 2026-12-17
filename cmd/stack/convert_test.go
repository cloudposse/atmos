package stack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestConvertStackRoundTrip(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "dev.yaml")
	hcl := filepath.Join(dir, "dev.atmos.hcl")
	dest := filepath.Join(dir, "result.yaml")
	input := "name: dev\nimport: [catalog/network]\nvars:\n  region: !env MISSING_REGION\n  vpc: !terraform.state network dev .id\n  literal: '${example}'\n  config: [true, 2, null]\n"
	require.NoError(t, os.WriteFile(source, []byte(input), 0o600))
	for _, args := range [][]string{{source, "--to", "hcl", "-o", hcl}, {hcl, "--to", "yaml", "-o", dest}} {
		cmd := newStackConvertCmd()
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
	}
	raw, err := os.ReadFile(hcl)
	require.NoError(t, err)
	require.Contains(t, string(raw), "atmos::terraform::state(")
	raw, err = os.ReadFile(dest)
	require.NoError(t, err)
	var expected, actual map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(input), &expected))
	require.NoError(t, yaml.Unmarshal(raw, &actual))
	require.Equal(t, expected, actual)
	require.Contains(t, string(raw), "!terraform.state")
	require.Contains(t, string(raw), "!env")
}

func TestConvertEndpoints(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "output")
	for _, test := range []struct {
		path, source, target string
	}{
		{"stack.tm.hcl", "stack {}", "yaml"},
		{"stack.yaml", "vars: {a: &base {}, b: *base}", "hcl"},
		{"duplicate.yaml", "vars: {a: 1, a: 2}", "hcl"},
		{"wrong.yaml", "name: dev", "unknown"},
		{"unicode.yaml", "vars: {'e\u0301': one, 'é': two}", "hcl"},
		{"duplicate.atmos.hcl", `vars = {region = "one", region = "two"}`, "yaml"},
	} {
		t.Run(test.path, func(t *testing.T) {
			path := filepath.Join(dir, test.path)
			require.NoError(t, os.WriteFile(path, []byte(test.source), 0o600))
			require.NoError(t, os.WriteFile(output, []byte("original"), 0o600))
			cmd := newStackConvertCmd()
			cmd.SetArgs([]string{path, "--to", test.target, "-o", output})
			require.Error(t, cmd.Execute())
			result, err := os.ReadFile(output)
			require.NoError(t, err)
			require.Equal(t, "original", string(result))
		})
	}
}

func TestConvertNamedStackStream(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "environments.atmos.hcl")
	require.NoError(t, os.WriteFile(path, []byte("stack \"dev\" {}\nstack \"prod\" {}"), 0o600))
	stream := filepath.Join(dir, "environments.yaml")
	restored := filepath.Join(dir, "restored.atmos.hcl")
	for _, args := range [][]string{{path, "-t", "yaml", "-o", stream}, {stream, "-t", "hcl", "-o", restored}} {
		cmd := newStackConvertCmd()
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
	}
	data, err := os.ReadFile(stream)
	require.NoError(t, err)
	require.Equal(t, "name: dev\n---\nname: prod\n", string(data))
	data, err = os.ReadFile(restored)
	require.NoError(t, err)
	require.Contains(t, string(data), `"dev"`)
	require.Contains(t, string(data), `"prod"`)
}
