package pro

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// symlinkOrSkip creates a symlink, skipping the test where the platform does not allow it (for example Windows
// without Developer Mode).
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not supported here: %v", err)
	}
}

// TestValidateChangeCount_RenameCountsOnce verifies that a staged rename, reported as one deletion and one addition,
// counts as a single changed file toward the limit (issue #3801).
func TestValidateChangeCount_RenameCountsOnce(t *testing.T) {
	additions := make([]string, 150)
	deletions := make([]string, 51)
	for i := range additions {
		additions[i] = fmt.Sprintf("new-%d.tf", i)
	}
	for i := range deletions {
		deletions[i] = fmt.Sprintf("old-%d.tf", i)
	}

	// 201 entries without rename detection exceed the limit of 200.
	require.ErrorIs(t, validateChangeCount(additions, deletions, nil), errUtils.ErrTooManyChanges)

	// One of them is a rename, so there are 200 changed files.
	renames := map[string]stagedRename{"new-0.tf": {oldPath: "old-0.tf", score: 100}}
	require.NoError(t, validateChangeCount(additions, deletions, renames))

	// A weak pairing (below git's default similarity) is not a rename and counts as two changes.
	weak := map[string]stagedRename{"new-0.tf": {oldPath: "old-0.tf", score: 30}}
	require.ErrorIs(t, validateChangeCount(additions, deletions, weak), errUtils.ErrTooManyChanges)

	// A rename whose old path is not among the deletions is not a pair and is counted normally.
	require.ErrorIs(t, validateChangeCount(additions, deletions, map[string]stagedRename{"new-0.tf": {oldPath: "elsewhere.tf", score: 100}}), errUtils.ErrTooManyChanges)
}

// TestBuildChanges_RenameCountsOnceEndToEnd verifies the rename count with a real staged rename.
func TestBuildChanges_RenameCountsOnceEndToEnd(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"old.tf": "resource {}\n"})
		runGit(t, dir, "mv", "old.tf", "new.tf")

		additions, deletions, err := detectChanges()
		require.NoError(t, err)
		renames, err := detectStagedRenames()
		require.NoError(t, err)
		assert.Equal(t, 1, countRenamePairs(additions, deletions, renames))
	})
}

// TestBuildChanges_TypeChangeToRegularFile verifies that a symlink replaced by a regular file (status T) is
// committed. Before, only A, M and D were detected, so the change was silently left out (issue #3801).
func TestBuildChanges_TypeChangeToRegularFile(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		writeFile(t, dir, "target.tf", "target\n")
		symlinkOrSkip(t, "target.tf", filepath.Join(dir, "config.tf"))
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "commit", "-m", "initial")

		require.NoError(t, os.Remove(filepath.Join(dir, "config.tf")))
		writeFile(t, dir, "config.tf", "now a regular file\n")
		runGit(t, dir, "add", "-A")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		require.Len(t, changes.Additions, 1)
		assert.Equal(t, "config.tf", changes.Additions[0].Path)
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("now a regular file\n")), changes.Additions[0].Contents)
		assert.Empty(t, changes.Deletions)
	})
}

// TestBuildChanges_SymlinksAreNotUploaded verifies that symlinks are skipped instead of followed. Following one
// uploaded its target as a regular file, replacing the link with a copy, and a link pointing outside the
// repository would upload that file.
func TestBuildChanges_SymlinksAreNotUploaded(t *testing.T) {
	initTestIO(t)

	t.Run("file replaced by a symlink (type change) keeps the file", func(t *testing.T) {
		withTempGitRepo(t, func(dir string) {
			commitInitial(t, dir, map[string]string{"config.tf": "regular\n", "target.tf": "target\n"})
			require.NoError(t, os.Remove(filepath.Join(dir, "config.tf")))
			symlinkOrSkip(t, "target.tf", filepath.Join(dir, "config.tf"))
			runGit(t, dir, "add", "-A")

			changes, err := buildChanges()
			require.NoError(t, err)
			assert.Nil(t, changes, "the type change is skipped and nothing is deleted")
		})
	})

	t.Run("new symlink to a file outside the repository is not uploaded", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "secret.txt")
		require.NoError(t, os.WriteFile(outside, []byte("secret\n"), 0o600))

		withTempGitRepo(t, func(dir string) {
			commitInitial(t, dir, map[string]string{"main.tf": "resource {}\n"})
			symlinkOrSkip(t, outside, filepath.Join(dir, "leak.txt"))
			writeFile(t, dir, "main.tf", "resource { changed = true }\n")
			runGit(t, dir, "add", "-A")

			changes, err := buildChanges()
			require.NoError(t, err)
			require.NotNil(t, changes)
			assert.Equal(t, []string{"main.tf"}, additionPaths(changes))
		})
	})
}

// TestCollectStagedContents_SkipsSubmodules verifies that a submodule (gitlink) entry is skipped with a warning
// instead of failing the command.
func TestCollectStagedContents_SkipsSubmodules(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"main.tf": "x\n"})
		head, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
		require.NoError(t, err)
		runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(string(head))+",vendor/module")
		writeFile(t, dir, "main.tf", "y\n")
		runGit(t, dir, "add", "main.tf")

		result, err := collectStagedContents([]string{"main.tf", "vendor/module"})
		require.NoError(t, err)
		require.Len(t, result, 1)
		assert.Equal(t, "main.tf", result[0].Path)
	})
}
