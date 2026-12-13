package toolchain

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/hashfile"
)

func TestWindowsExposureCacheBoundaries(t *testing.T) {
	t.Run("cache creation error", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows SystemBinaryDir boundary")
		}
		cacheFile := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(cacheFile, nil, 0o600))
		t.Setenv("ATMOS_XDG_CACHE_HOME", cacheFile)
		dir, err := SystemBinaryDir(filepath.Join(t.TempDir(), "demo.exe"))
		require.Empty(t, dir)
		require.ErrorIs(t, err, errUtils.ErrFileOperation)
		var cause *os.PathError
		require.ErrorAs(t, err, &cause)
	})
	sourceDir, cacheDir := t.TempDir(), t.TempDir()
	name := "probe.exe"
	sourcePath := filepath.Join(sourceDir, name)
	require.NoError(t, os.WriteFile(sourcePath, []byte("selected"), 0o700))
	cache, err := os.OpenRoot(cacheDir)
	require.NoError(t, err)
	defer cache.Close()
	digest, err := hashfile.HashNamedFiles(map[string]string{name: sourcePath}, nil)
	require.NoError(t, err)

	// A directory entry at the executable path must never masquerade as a file.
	require.NoError(t, cache.Mkdir(name, 0o700))
	exposed, err := windowsBinaryDir(sourcePath, cache)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(cacheDir, digest), exposed)
	require.NoError(t, cache.RemoveAll(digest))

	// A redirect at a digest directory is not a published executable directory.
	err = os.Symlink(sourceDir, filepath.Join(cacheDir, digest))
	// Windows reports ERROR_PRIVILEGE_NOT_HELD separately from access denied.
	const privilegeNotHeld = syscall.Errno(1314)
	if runtime.GOOS == "windows" && (errors.Is(err, os.ErrPermission) || errors.Is(err, privilegeNotHeld)) {
		t.Skipf("test runner cannot create a directory symlink: %v", err)
	}
	require.NoError(t, err)
	_, err = windowsBinaryDir(sourcePath, cache)
	require.ErrorIs(t, err, ErrFileOperation)
	require.NoError(t, cache.Remove(digest))

	// Matching bytes outside the cache are not proof of a published copy.
	require.NoError(t, cache.Mkdir(digest, 0o700))
	require.NoError(t, cache.Symlink(sourcePath, filepath.Join(digest, name)))
	_, err = windowsBinaryDir(sourcePath, cache)
	require.ErrorIs(t, err, ErrFileOperation)
}

func TestWindowsExposureRetainsCacheDirectoryHandle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows denies renaming the directory while os.OpenRoot holds it open")
	}
	dir := t.TempDir()
	original := filepath.Join(dir, "cache")
	require.NoError(t, os.Mkdir(original, 0o700))
	cache, err := os.OpenRoot(original)
	require.NoError(t, err)
	defer cache.Close()
	require.NoError(t, os.Rename(original, filepath.Join(dir, "moved")))
	require.NoError(t, os.Mkdir(original, 0o700))
	binary := filepath.Join(dir, "probe.exe")
	require.NoError(t, os.WriteFile(binary, []byte("selected"), 0o700))
	_, err = windowsBinaryDir(binary, cache)
	require.ErrorIs(t, err, ErrFileOperation)
	require.NoFileExists(t, filepath.Join(original, "probe.exe"))
	require.FileExists(t, filepath.Join(dir, "moved", "probe.exe"))
}
