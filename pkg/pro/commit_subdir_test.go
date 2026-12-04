package pro

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildChanges_FromSubdirectory reproduces the subdirectory problem noted on issue #3801: git reports staged paths
// relative to the repository root, so reading them relative to the current directory failed when the command ran
// from a subdirectory. Files are now read from the repository root, and the API still receives repository-relative
// paths.
func TestBuildChanges_FromSubdirectory(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"README.md": "readme\n"})
		writeFile(t, dir, "root.tf", "root\n")
		writeFile(t, dir, filepath.Join("components", "vpc", "main.tf"), "vpc\n")
		runGit(t, dir, "add", "-A")

		t.Chdir(filepath.Join(dir, "components"))

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		require.Len(t, changes.Additions, 2)
		// Paths are repository-relative with forward slashes, as git reports them, in git's sorted order.
		assert.Equal(t, "components/vpc/main.tf", changes.Additions[0].Path)
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("vpc\n")), changes.Additions[0].Contents)
		assert.Equal(t, "root.tf", changes.Additions[1].Path)
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("root\n")), changes.Additions[1].Contents)
	})
}

// TestBuildChanges_FromSubdirectory_SizeLimit verifies that the size limit is applied to the file at its repository
// path when running from a subdirectory, so an oversized renamed file still keeps its original.
func TestBuildChanges_FromSubdirectory_SizeLimit(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"big.bin": overLimitContent, filepath.Join("sub", "keep.txt"): "x\n"})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "moved"), 0o755))
		runGit(t, dir, "mv", "big.bin", "moved/big.bin")

		t.Chdir(filepath.Join(dir, "sub"))

		changes, err := buildChanges()
		require.NoError(t, err)
		assert.Nil(t, changes, "the oversized rename is skipped and its original kept")
	})
}

// TestGitRepoRoot verifies the repository root from a subdirectory, and that a git failure outside a repository is
// returned.
func TestGitRepoRoot(t *testing.T) {
	withTempGitRepo(t, func(dir string) {
		writeFile(t, dir, filepath.Join("a", "b", "x.txt"), "x\n")
		t.Chdir(filepath.Join(dir, "a", "b"))

		root, err := gitRepoRoot()
		require.NoError(t, err)
		want, err := filepath.EvalSymlinks(dir)
		require.NoError(t, err)
		got, err := filepath.EvalSymlinks(root)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("outside a repository", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
		t.Chdir(dir)

		root, err := gitRepoRoot()
		require.Error(t, err)
		assert.Empty(t, root)
	})
}

// TestBuildChanges_FromSubdirectoryWithDiffRelative verifies that `diff.relative=true` does not make git report paths
// relative to the current directory, which would read the wrong file or miss changes outside it.
func TestBuildChanges_FromSubdirectoryWithDiffRelative(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		runGit(t, dir, "config", "diff.relative", "true")
		commitInitial(t, dir, map[string]string{"README.md": "readme\n"})
		writeFile(t, dir, "main.tf", "root\n")
		writeFile(t, dir, filepath.Join("components", "main.tf"), "component\n")
		runGit(t, dir, "add", "-A")

		t.Chdir(filepath.Join(dir, "components"))

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		require.Len(t, changes.Additions, 2)
		assert.Equal(t, "components/main.tf", changes.Additions[0].Path)
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("component\n")), changes.Additions[0].Contents)
		assert.Equal(t, "main.tf", changes.Additions[1].Path)
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("root\n")), changes.Additions[1].Contents)
	})
}

// TestGitRepoRoot_TrailingWhitespace verifies that a repository directory whose name ends with a space is kept as-is.
func TestGitRepoRoot_TrailingWhitespace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow directory names that end with a space")
	}
	dir := filepath.Join(t.TempDir(), "repo ")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	runGit(t, dir, "init")
	t.Chdir(dir)

	root, err := gitRepoRoot()
	require.NoError(t, err)
	want, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	got, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
