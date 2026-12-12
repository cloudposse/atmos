package atlantis

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestAtlantisPathsThroughRepositoryAlias(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "checkout")
	alias := filepath.Join(parent, "logical-checkout")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "project"), 0o755))
	if err := os.Symlink(repo, alias); err != nil {
		t.Skipf("creating the checkout symlink requires symlink support: %v", err)
	}

	paths := atlantisPaths{repository: repo, commandDir: filepath.Join(alias, "project")}
	pattern := filepath.Join("components", "app", "**", "*")
	target := filepath.Join(alias, pattern)
	got, err := paths.relativeToRepository(target)
	require.NoError(t, err)
	require.Equal(t, "components/app/**/*", got)

	watches, err := paths.relativeWatches([]string{
		filepath.Join(repo, pattern),
		filepath.Join(alias, "project", "stacks", "dev.yaml"),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"../components/app/**/*", "stacks/dev.yaml"}, watches)

	paths.stacksDir = filepath.Join(alias, "project")
	require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, "common.yaml"), nil, 0o600))
	require.NoError(t, os.Symlink("common.yaml", filepath.Join(paths.stacksDir, "dev.yaml")))
	watches, err = paths.watchManifests("dev", nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"dev.yaml", "common.yaml"}, watches)

	outside := filepath.Join(parent, "outside")
	require.NoError(t, os.Mkdir(outside, 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, "external")))
	_, err = paths.relativeWatches([]string{filepath.Join(alias, "external", "absent.yaml")})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	_, err = paths.relativeToRepository(filepath.Join(alias, "..", "outside", "file.yaml"))
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}
