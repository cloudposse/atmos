package stack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestStackExportCommand(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("ATMOS_BASE_PATH", root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	require.NoError(t, os.WriteFile("atmos.yaml", []byte("base_path: .\nstacks:\n  base_path: stacks\n  included_paths: ['**/*.atmos.star']\n"), 0o600))
	require.NoError(t, os.Mkdir("stacks", 0o700))
	require.NoError(t, os.WriteFile(filepath.Join("stacks", "app.atmos.star"), []byte(`s = stack.new("prod")
net = component.new("network", stack=s)
component.new("app", stack=s, vars={"id": net.output("id")})`), 0o600))

	for _, tc := range []struct {
		name            string
		args            []string
		output, failure string
	}{
		{"default YAML", []string{"-s", "prod"}, "!terraform.state network prod .id", ""},
		{"native HCL", []string{"--stack", "prod", "--format", "hcl"}, "atmos::terraform::state", ""},
		{"unknown stack", []string{"-s", "dev"}, "", "no Starlark declaration"},
		{"invalid format", []string{"-s", "prod", "-f", "json"}, "", "expected format yaml or hcl"},
		{"missing stack", []string{"-f", "yaml"}, "", "required flag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout := initStackConfigTestWriter(t)
			cmd := newStackExportCmd()
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			cmd.SetArgs(tc.args)
			err := cmd.ExecuteContext(t.Context())
			if tc.failure != "" {
				require.ErrorContains(t, err, tc.failure)
				require.Empty(t, stdout.String())
				return
			}
			require.NoError(t, err)
			require.Contains(t, stdout.String(), tc.output)
		})
	}
}

func TestStackExportInvalidConfig(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_BASE_PATH", root)
	require.NoError(t, os.WriteFile("atmos.yaml", []byte("stacks: ["), 0o600))
	stdout := initStackConfigTestWriter(t)
	cmd := newStackExportCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"-s", "prod"})
	require.ErrorContains(t, cmd.ExecuteContext(t.Context()), "yaml")
	require.Empty(t, stdout.String())
}

func TestStarlarkEditsPreserveSource(t *testing.T) {
	resetEditFlags(t)
	chdirToValidAtmosProject(t)
	flagStack, flagComponent = "nonprod", "mycomponent"
	flagFile = filepath.Join(t.TempDir(), "service.atmos.star")
	const src = `s = stack.new("nonprod")
component.new("mycomponent", stack=s, vars={"region": "us-east-1"})`
	require.NoError(t, os.WriteFile(flagFile, []byte(src), 0o600))
	for name, run := range map[string]func() error{
		"set":    func() error { return runStackSet([]string{"vars.region", "us-west-2"}) },
		"delete": func() error { return runStackDelete([]string{"vars.region"}) },
		"format": runStackFormat,
	} {
		t.Run(name, func(t *testing.T) {
			err := run()
			require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
			require.ErrorContains(t, err, flagFile)
			got, err := os.ReadFile(flagFile)
			require.NoError(t, err)
			require.Equal(t, src, string(got))
		})
	}
}
