package filesystem

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config/homedir"
)

func TestDisplayPathInstallDestination(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("HOME", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)

	cachePath := filepath.Join(".cache", "atmos", "toolchain", "bin", "tool")
	binary := filepath.Join(home, cachePath)
	t.Chdir(home)
	assert.Equal(t, cachePath, DisplayPath(binary))
	assert.Empty(t, DisplayPath(""))
	assert.Equal(t, cachePath, DisplayPath(cachePath))

	project := filepath.Join(home, "project")
	require.NoError(t, os.Mkdir(project, 0o700))
	t.Chdir(project)
	assert.Equal(t, filepath.Join("~", cachePath), DisplayPath(binary))
	assert.Equal(t, "~", DisplayPath(home))

	external := filepath.Join(home+"-shared", "bin", "tool")
	assert.Equal(t, external, DisplayPath(external))
}
