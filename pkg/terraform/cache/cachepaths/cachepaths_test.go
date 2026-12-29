package cachepaths

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTLSSubdir(t *testing.T) {
	assert.Equal(t, "terraform/registry/tls", TLSSubdir)
}

func TestRegistryRoot_DefaultLocation(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", cacheHome)

	root, err := RegistryRoot("")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(cacheHome, "atmos", "terraform", "registry"), root)
	assert.NoDirExists(t, root, "resolving the root must not create it")
}

func TestRegistryRoot_ConfiguredLocation(t *testing.T) {
	location := filepath.Join(t.TempDir(), "registry")

	root, err := RegistryRoot(location)
	require.NoError(t, err)
	assert.Equal(t, location, root)
}

func TestTLSDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "registry")
	assert.Equal(t, filepath.Join(root, "tls"), TLSDir(root))
}
