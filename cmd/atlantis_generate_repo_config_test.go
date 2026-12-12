package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAtlantisGenerateRepoConfigCmd(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join("..", "examples", "demo-atlantis"))))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)

	cmd := atlantisGenerateRepoConfigCmd
	require.NoError(t, cmd.RunE(cmd, nil))
	data, err := os.ReadFile("atlantis.yaml")
	require.NoError(t, err)
	var config schema.AtlantisConfigOutput
	require.NoError(t, yaml.Unmarshal(data, &config))
	require.Equal(t, 3, config.Version)
	require.Len(t, config.Projects, 2)
	require.ElementsMatch(t, []string{"demo-hello", "qa-hello"}, []string{config.Projects[0].Name, config.Projects[1].Name})

	flag := cmd.Flags().Lookup("config-template")
	original, changed := flag.Value.String(), flag.Changed
	t.Cleanup(func() {
		require.NoError(t, flag.Value.Set(original))
		flag.Changed = changed
	})
	require.NoError(t, cmd.Flags().Set("config-template", "missing"))
	require.ErrorIs(t, cmd.RunE(cmd, nil), errUtils.ErrAtlantisRepositoryConfig)
	after, err := os.ReadFile("atlantis.yaml")
	require.NoError(t, err)
	require.Equal(t, data, after)
}
