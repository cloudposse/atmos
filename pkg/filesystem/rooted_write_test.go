package filesystem

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestWriteFileInRoot(t *testing.T) {
	fixture := t.TempDir()
	root := filepath.Join(fixture, "tree")
	alias := filepath.Join(fixture, "alias")
	require.NoError(t, os.Mkdir(root, 0o700))
	if err := os.Symlink(root, alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege required: %v", err)
		}
		require.NoError(t, err)
	}
	write := func(name string) error { return WriteFileInRoot(alias, name, []byte("new"), 0o644, 0o755) }
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(realDir, 0o700))
	require.NoError(t, os.Symlink(realDir, filepath.Join(root, "absolute")))
	require.NoError(t, os.Symlink("absolute", filepath.Join(root, "relative")))
	require.NoError(t, write(filepath.Join(alias, "relative", "one", "two", "file")))
	file := filepath.Join(realDir, "one", "two", "file")
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	require.NoError(t, os.Symlink(file, filepath.Join(root, "leaf")))
	require.NoError(t, os.WriteFile(file, []byte("longer"), 0o600))
	require.NoError(t, write("leaf"))
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	require.NoError(t, os.Symlink("missing", filepath.Join(root, "dangling")))
	require.ErrorContains(t, write(filepath.Join("dangling", "nested", "file")), "failed to make dirs")
	require.NoDirExists(t, filepath.Join(root, "missing"))
	require.NoError(t, os.Symlink("cycle", filepath.Join(root, "cycle")))
	require.ErrorIs(t, write("cycle"), errUtils.ErrWriteFile)
}

func TestWriteFileInRootBoundary(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	if err := os.Symlink(other, filepath.Join(root, "dir")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege required: %v", err)
		}
		require.NoError(t, err)
	}
	file := filepath.Join(other, "fixture")
	require.NoError(t, os.WriteFile(file, []byte("original"), 0o600))
	require.NoError(t, os.Symlink(file, filepath.Join(root, "file")))
	require.NoError(t, os.Symlink(filepath.Join(other, "missing"), filepath.Join(root, "missing")))
	for _, name := range []string{"", file, "file", "missing", filepath.Join("dir", "nested", "output"), filepath.Join("..", "sibling")} {
		require.ErrorIs(t, WriteFileInRoot(root, name, nil, 0o600, 0o700), errUtils.ErrWriteFile, name)
	}
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
	require.NoFileExists(t, filepath.Join(other, "missing"))
	require.NoDirExists(t, filepath.Join(other, "nested"))
}

func TestWriteFileAtomicInRootLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	options := WriteOptions{Mode: 0o600}
	write := func(name, content string) error { return WriteFileAtomicInRoot(dir, name, []byte(content), options) }
	require.NoError(t, write("report", "original"))
	file := filepath.Join(dir, "report")
	// Capture the original ID from a handle. On Windows os.Stat can defer
	// looking up the ID by name until after the replacement.
	original, err := os.Open(file)
	require.NoError(t, err)
	before, err := original.Stat()
	require.NoError(t, original.Close())
	require.NoError(t, err)
	require.ErrorIs(t, write("report", "duplicate"), os.ErrExist)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
	options = WriteOptions{Overwrite: true, Mode: 0o644}
	require.NoError(t, write("report", "new"))
	after, err := os.Stat(file)
	require.NoError(t, err)
	require.False(t, os.SameFile(before, after))
	require.Equal(t, before.Mode().Perm(), after.Mode().Perm())
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	require.NoError(t, write("second", "fresh"))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 2, "no staged files remain")
	require.ErrorIs(t, write("missing/file", ""), os.ErrNotExist)
	require.NoDirExists(t, filepath.Join(dir, "missing"))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "directory"), 0o700))
	require.ErrorIs(t, write("directory", ""), os.ErrInvalid)
	require.ErrorIs(t, write(".", ""), os.ErrInvalid)
	require.ErrorIs(t, WriteFileAtomicInRoot(filepath.Join(dir, "missing"), "file", nil, options), os.ErrNotExist)
}

func TestWriteFileAtomicInRootDirectoryLinks(t *testing.T) {
	t.Parallel()
	dir, other := t.TempDir(), t.TempDir()
	if err := os.Symlink(other, filepath.Join(dir, "other")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		require.NoError(t, err)
	}
	for _, overwrite := range []bool{false, true} {
		err := WriteFileAtomicInRoot(dir, filepath.Join("other", "file"), nil, WriteOptions{Mode: 0o600, Overwrite: overwrite})
		require.ErrorContains(t, err, "outside root")
	}
	entries, err := os.ReadDir(other)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestWriteFileInRootInvalidDestinations(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string) error { return WriteFileInRoot(dir, name, nil, 0o600, 0o700) }
	require.ErrorIs(t, write("folder"+string(filepath.Separator)), os.ErrInvalid)
	require.ErrorContains(t, write("."), "failed to write")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "folder"), 0o700))
	require.ErrorContains(t, write("folder"), "failed to write")
	require.ErrorIs(t, WriteFileInRoot(filepath.Join(dir, "absent"), "file", nil, 0o600, 0o700), os.ErrNotExist)
	require.NoError(t, write("missing/./file"))
	require.FileExists(t, filepath.Join(dir, "missing", "file"))
	require.NoError(t, write("another/./nested/./file"))
	require.FileExists(t, filepath.Join(dir, "another", "nested", "file"))
}

func TestWriteFileAtomicInRootReadOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "report")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	require.NoError(t, os.Chmod(path, 0o444))
	t.Cleanup(func() { require.NoError(t, os.Chmod(path, 0o600)) })
	before, err := os.Stat(path)
	require.NoError(t, err)
	require.NoError(t, WriteFileAtomicInRoot(dir, "report", []byte("updated"), WriteOptions{Overwrite: true, Mode: 0o600}))
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, before.Mode().Perm(), after.Mode().Perm())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "updated", string(data))
}
