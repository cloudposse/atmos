package cache

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestRegistryTLSDir_UnresolvableLocationReportsNotOK(t *testing.T) {
	useTempCacheHome(t)

	// A "~user" location cannot be expanded.
	dir, ok := registryTLSDir(atmosConfigWithRegistryLocation("~nosuchuser/cache"))
	assert.False(t, ok)
	assert.Empty(t, dir)
}

func TestRegistryTLSDirsUnder_NoDirectoryToReport(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()

	assert.Nil(t, registryTLSDirsUnder(atmosConfigWithRegistryLocation(filepath.Join(root, "reg")), ""), "an empty root has nothing to be relative to")
	assert.Nil(t, registryTLSDirsUnder(atmosConfigWithRegistryLocation("~nosuchuser/cache"), root), "an unresolvable location adds no exclusion")
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(atmosConfigWithRegistryLocation("~nosuchuser/cache"), root))
}

func TestCheckRootOutsideRegistryTLSDir(t *testing.T) {
	useTempCacheHome(t)
	base := t.TempDir()
	location := filepath.Join(base, "reg")
	tlsDir := filepath.Join(location, "tls")
	require.NoError(t, os.MkdirAll(tlsDir, 0o755))

	tests := []struct {
		name    string
		config  string
		root    string
		wantErr bool
	}{
		{name: "empty root is accepted", config: location, root: ""},
		{name: "unresolvable location is accepted", config: "~nosuchuser/cache", root: tlsDir},
		{name: "root equal to the directory is rejected", config: location, root: tlsDir, wantErr: true},
		{name: "root below the directory is rejected", config: location, root: filepath.Join(tlsDir, "sub"), wantErr: true},
		{name: "root next to the directory is accepted", config: location, root: filepath.Join(location, "providers")},
		{name: "root above the directory is accepted", config: location, root: base},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRootOutsideRegistryTLSDir(atmosConfigWithRegistryLocation(tt.config), tt.root)
			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrCacheRootInExcludedDir)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAtOrBelow(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a")

	assert.True(t, atOrBelow(dir, dir), "a path equals itself")
	assert.True(t, atOrBelow(dir, filepath.Join(dir, "b", "c")))
	assert.False(t, atOrBelow(dir, base))
	assert.False(t, atOrBelow(dir, filepath.Join(base, "ab")), "a sibling sharing a name prefix is not below")
}

func TestOnDiskSpelling_KeepsMissingComponentsAsWritten(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(base, "exists"), 0o755))

	got := onDiskSpelling(filepath.Join(base, "exists", "missing", "deeper"))
	assert.Equal(t, filepath.Join(base, "exists", "missing", "deeper"), got)

	// The file system root has no components and stays as it is.
	root := filepath.VolumeName(base) + string(filepath.Separator)
	assert.Equal(t, root, onDiskSpelling(root))
}

func TestEntryNameOnDisk(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Real.txt"), []byte("x"), 0o644))

	name, ok := entryNameOnDisk(dir, "Real.txt")
	assert.True(t, ok)
	assert.Equal(t, "Real.txt", name)

	_, ok = entryNameOnDisk(dir, "absent.txt")
	assert.False(t, ok, "a missing entry is reported as such")
}

func TestEntryNameOnDisk_UnlistableDirKeepsName(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced here")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file.txt"), []byte("x"), 0o644))
	// Search-only permission lets Lstat succeed while listing fails.
	require.NoError(t, os.Chmod(dir, 0o111))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	name, ok := entryNameOnDisk(dir, "file.txt")
	assert.True(t, ok)
	assert.Equal(t, "file.txt", name, "the name as written is used when the directory cannot be listed")
}

func TestResolveExisting(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	// A path that does not exist keeps its missing tail below the resolved part.
	assert.Equal(t, filepath.Join(base, "x", "y"), resolveExisting(filepath.Join(base, "x", "y")))

	// A relative path is made absolute.
	t.Chdir(base)
	assert.Equal(t, filepath.Join(base, "rel"), resolveExisting("rel"))
}

func TestRelativeBelow(t *testing.T) {
	base := t.TempDir()

	rel, ok := relativeBelow(base, filepath.Join(base, "a", "b"))
	assert.True(t, ok)
	assert.Equal(t, "a/b", rel)

	for _, path := range []string{base, filepath.Dir(base), filepath.Join(base, "..", "elsewhere")} {
		_, ok = relativeBelow(base, path)
		assert.False(t, ok, path)
	}
}
