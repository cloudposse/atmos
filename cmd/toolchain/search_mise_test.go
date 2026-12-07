package toolchain

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	registrycmd "github.com/cloudposse/atmos/cmd/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/schema"
	tc "github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

func TestMiseDiscoveryCommands(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"first", "second"} {
		require.NoError(t, os.WriteFile(filepath.Join(d, n+".toml"), []byte("aliases=[\"alias-"+n+"\"]\nbackends=[\"aqua:example/"+n+"\"]"), 0o600))
	}
	existing := tc.GetAtmosConfig()
	t.Cleanup(func() { tc.SetAtmosConfig(existing) })
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: t.TempDir(), Registries: []schema.ToolchainRegistry{{Name: "fixture", Type: "mise", Source: d}}}}
	tc.SetAtmosConfig(cfg)
	var output bytes.Buffer
	setAliasOutput(t, &output)
	bin := tc.NewInstaller().GetBinaryPath("example", "first", "1.0", "first")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	require.NoError(t, os.WriteFile(bin, []byte("fixture"), 0o700))
	parent := registrycmd.GetRegistryCommand()
	search, _, err := parent.Find([]string{"search"})
	require.NoError(t, err)
	list, _, err := parent.Find([]string{"list"})
	require.NoError(t, err)
	for _, c := range []struct {
		cmd         *cobra.Command
		flags, args []string
		name        string
	}{
		{searchAliasCmd, []string{"--registry=fixture", "--format=json", "--installed-only"}, []string{"alias-"}, "first"},
		{search, []string{"--registry=fixture", "--format=json", "--available-only"}, []string{"example/"}, "second"},
		{list, []string{"--format=json", "--offset=1", "--limit=1"}, []string{"fixture"}, "second"},
	} {
		func() {
			cmd := c.cmd
			require.NoError(t, cmd.ParseFlags(c.flags))
			defer cmd.Flags().Visit(func(f *pflag.Flag) { _ = f.Value.Set(f.DefValue); f.Changed = false })
			output.Reset()
			require.NoError(t, cmd.RunE(cmd, c.args))
			var rows []registry.Tool
			require.NoError(t, json.Unmarshal(output.Bytes(), &rows))
			require.Len(t, rows, 1)
			require.Equal(t, c.name, rows[0].Name)
			require.Equal(t, "aqua:example/"+c.name, rows[0].Backend)
		}()
	}
}
