//go:build unix

package toolchain

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestForwardingWrapperPermissions(t *testing.T) {
	const fixture = "ATMOS_TEST_FORWARDING_EXECUTABLE"
	if binary := os.Getenv(fixture); binary != "" {
		// Restrict only wrapper creation in the isolated child. Go coverage also
		// creates directories and needs the original mask during teardown.
		previous := unix.Umask(0o100)
		defer unix.Umask(previous)
		dir, err := forwardingBinaryDir(binary)
		require.NoError(t, err)
		info, err := os.Stat(filepath.Join(dir, filepath.Base(binary)))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
		return
	}
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	binary := filepath.Join(t.TempDir(), "demo")
	dir, err := forwardingBinaryDir(binary)
	require.NoError(t, err)
	path := filepath.Join(dir, "demo")
	t.Run("creation", func(t *testing.T) {
		require.NoError(t, os.Remove(path))
		command := exec.Command(os.Args[0], "-test.run=^TestForwardingWrapperPermissions$")
		command.Env = append(os.Environ(), fixture+"="+binary)
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
	})
	t.Run("cache-hit", func(t *testing.T) {
		require.NoError(t, os.Chmod(path, 0o600))
		_, err := forwardingBinaryDir(binary)
		require.NoError(t, err)
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	})
}
