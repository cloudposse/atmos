package toolchain

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestPackageCommandsReadInstallPolicyAndPins(t *testing.T) {
	require.Contains(t, installCmd.Flags().Lookup("reinstall").Usage, "Matching host packages are skipped")
	setAliasOutput(t, io.Discard)
	cleanup, dir := setupTestEnvironment(t)
	defer cleanup()
	cfg := toolchain.GetAtmosConfig()
	cfg.Toolchain.Aliases = map[string]string{"headers": "system:libssl-dev"}
	cfg.Toolchain.Prefer = []string{"apt"}
	t.Setenv("PATH", dir)
	t.Setenv("ATMOS_XDG_DATA_HOME", dir)
	run := func(cmd *cobra.Command, args ...string) error {
		cmd.SetArgs(args)
		return cmd.ExecuteContext(t.Context())
	}
	flag := addCmd.Flags().Lookup("default")
	previousValue, previousChanged := flag.Value.String(), flag.Changed
	t.Cleanup(func() { require.NoError(t, flag.Value.Set(previousValue)); flag.Changed = previousChanged })
	require.NoError(t, addCmd.Flags().Set("default", "false"))
	cfg.Toolchain.Aliases["loop"] = "loop"
	require.ErrorContains(t, addCmd.RunE(addCmd, []string{"loop"}), "circular")
	require.NoError(t, addCmd.RunE(addCmd, []string{"headers"}))
	require.ErrorContains(t, addCmd.RunE(addCmd, []string{"headers@1.2"}), "--default")
	require.NoError(t, addCmd.Flags().Set("default", "true"))
	t.Setenv("ATMOS_TOOLCHAIN_DEFAULT", "true")
	require.NoError(t, addCmd.RunE(addCmd, []string{"headers@1.2"}))
	contents, err := os.ReadFile(filepath.Join(dir, ".tool-versions"))
	require.NoError(t, err)
	require.Equal(t, "headers 1.2\n", string(contents))
	require.NoError(t, run(packagesCommand(), "status"))
	require.ErrorContains(t, run(packagesCommand(), "install", "headers", "--viewport", "--dry-run"), "cannot satisfy")
	require.ErrorContains(t, run(packagesCommand(), "install", "--max-concurrency", "0"), "at least 1")
	t.Setenv(maxConcurrencyEnvVar, "0")
	require.ErrorContains(t, run(packagesCommand(), "install"), "at least 1")
	require.ErrorContains(t, run(packagesCommand(), "install", "--max-concurrency", "2"), "cannot satisfy")
	require.ErrorContains(t, runInstall(installCmd, []string{"headers"}), "at least 1")
	t.Setenv(maxConcurrencyEnvVar, "2")
	require.ErrorContains(t, runInstall(installCmd, []string{"headers"}), "cannot satisfy")
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, nil, 0o600))
	require.NoError(t, runInstall(installCmd, nil))
	require.Error(t, runInstall(installCmd, []string{"a/b/c@1"}))
	require.Error(t, runInstall(installCmd, []string{"a/b/c@1", "a/b/c@2"}))
}
