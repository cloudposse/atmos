package pro

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

// overLimitContent is larger than the commit API's 2 MiB file limit.
var overLimitContent = strings.Repeat("x", maxFileSizeBytes+1024)

// commitInitial writes files and records them in an initial commit.
func commitInitial(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		writeFile(t, dir, name, content)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "initial")
}

// additionPaths returns the paths of the additions in changes.
func additionPaths(changes *dtos.CommitChanges) []string {
	paths := make([]string, 0, len(changes.Additions))
	for _, a := range changes.Additions {
		paths = append(paths, a.Path)
	}
	return paths
}

// deletionPaths returns the paths of the deletions in changes.
func deletionPaths(changes *dtos.CommitChanges) []string {
	paths := make([]string, 0, len(changes.Deletions))
	for _, d := range changes.Deletions {
		paths = append(paths, d.Path)
	}
	return paths
}

// TestBuildChanges_SkippedRenameKeepsOldFile reproduces issue #3801: when the new path of a staged rename cannot be
// committed (over the size limit or not allowed by the path rules), the deletion of the old path must not be sent
// on its own, or the commit would remove the file from the branch.
func TestBuildChanges_SkippedRenameKeepsOldFile(t *testing.T) {
	initTestIO(t)

	tests := []struct {
		name  string
		files map[string]string
		stage func(t *testing.T, dir string)
	}{
		{
			name:  "git mv of a file over the size limit",
			files: map[string]string{"big.bin": overLimitContent},
			stage: func(t *testing.T, dir string) {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "moved"), 0o755))
				runGit(t, dir, "mv", "big.bin", "moved/big.bin")
			},
		},
		{
			name:  "git mv into .github/",
			files: map[string]string{"ci.yml": "name: CI\n"},
			stage: func(t *testing.T, dir string) {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
				runGit(t, dir, "mv", "ci.yml", ".github/workflows/ci.yml")
			},
		},
		{
			name:  "explicit delete and add of a file over the size limit",
			files: map[string]string{"big.bin": overLimitContent},
			stage: func(t *testing.T, dir string) {
				require.NoError(t, os.Rename(filepath.Join(dir, "big.bin"), filepath.Join(dir, "big-renamed.bin")))
				runGit(t, dir, "rm", "--cached", "big.bin")
				runGit(t, dir, "add", "big-renamed.bin")
			},
		},
		{
			name:  "explicit delete and add into .github/ with a space in the path",
			files: map[string]string{"my ci.yml": "name: CI\n"},
			stage: func(t *testing.T, dir string) {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
				require.NoError(t, os.Rename(filepath.Join(dir, "my ci.yml"), filepath.Join(dir, ".github", "workflows", "my ci.yml")))
				runGit(t, dir, "add", "-A")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTempGitRepo(t, func(dir string) {
				commitInitial(t, dir, tt.files)
				tt.stage(t, dir)

				changes, err := buildChanges()
				require.NoError(t, err)
				// Nothing else is staged, so nothing is left to commit: no deletion-only commit is produced.
				assert.Nil(t, changes)
			})
		})
	}
}

// TestBuildChanges_SkippedRenameKeepsOtherChanges verifies that only the deletion paired with the skipped rename is
// dropped: the other staged changes, including an unrelated deletion, are still committed.
func TestBuildChanges_SkippedRenameKeepsOtherChanges(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{
			"big.bin":     overLimitContent,
			"main.tf":     "resource {}\n",
			"obsolete.tf": "old\n",
		})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "moved"), 0o755))
		runGit(t, dir, "mv", "big.bin", "moved/big.bin")
		writeFile(t, dir, "main.tf", "resource { changed = true }\n")
		runGit(t, dir, "rm", "obsolete.tf")
		runGit(t, dir, "add", "-A")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		assert.Equal(t, []string{"main.tf"}, additionPaths(changes))
		assert.Equal(t, []string{"obsolete.tf"}, deletionPaths(changes))
	})
}

// TestBuildChanges_CommittableRenameSendsBothSides is the negative case: a rename whose new path can be committed
// still sends the addition of the new path and the deletion of the old path.
func TestBuildChanges_CommittableRenameSendsBothSides(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"old.tf": "resource {}\n"})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "modules"), 0o755))
		runGit(t, dir, "mv", "old.tf", "modules/new.tf")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		assert.Equal(t, []string{"modules/new.tf"}, additionPaths(changes))
		assert.Equal(t, []string{"old.tf"}, deletionPaths(changes))
	})
}

// TestBuildChanges_UnpairedDeletionWithSkippedFileFails covers a skipped file next to a deletion that git cannot pair
// with anything: a move whose content was completely rewritten, or an unrelated deletion. They cannot be told apart,
// so the command fails before submitting (it no longer guesses that the deletion is unrelated). Unstaging only the
// skipped file then commits the deletion, and a deletion with no skipped file next to it is committed as usual.
func TestBuildChanges_UnpairedDeletionWithSkippedFileFails(t *testing.T) {
	initTestIO(t)

	t.Run("move into .github/ with the content completely rewritten", func(t *testing.T) {
		withTempGitRepo(t, func(dir string) {
			commitInitial(t, dir, map[string]string{"ci.yml": "alpha\nbeta\ngamma\n"})
			require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
			runGit(t, dir, "mv", "ci.yml", ".github/workflows/ci.yml")
			writeFile(t, dir, filepath.Join(".github", "workflows", "ci.yml"), "one\ntwo\nthree\nfour\n")
			runGit(t, dir, "add", "-A")

			renames, err := detectStagedRenames()
			require.NoError(t, err)
			require.Empty(t, renames, "precondition: git cannot pair a completely rewritten move")

			changes, err := buildChanges()
			require.ErrorIs(t, err, errUtils.ErrAmbiguousSkippedRename)
			assert.Contains(t, err.Error(), "skipped: .github/workflows/ci.yml; deleted: ci.yml")
			assert.Nil(t, changes, "nothing is submitted")
		})
	})

	t.Run("unrelated deletion next to a skipped file, then unstaging the skipped file", func(t *testing.T) {
		withTempGitRepo(t, func(dir string) {
			commitInitial(t, dir, map[string]string{"obsolete.tf": "old\n"})
			runGit(t, dir, "rm", "obsolete.tf")
			writeFile(t, dir, "new-big.bin", overLimitContent)
			runGit(t, dir, "add", "new-big.bin")

			changes, err := buildChanges()
			require.ErrorIs(t, err, errUtils.ErrAmbiguousSkippedRename)
			assert.Contains(t, err.Error(), "skipped: new-big.bin; deleted: obsolete.tf")
			assert.Nil(t, changes)

			// As the hint says: when the deletion is unrelated, unstage only the skipped file.
			runGit(t, dir, "restore", "--staged", "new-big.bin")

			changes, err = buildChanges()
			require.NoError(t, err)
			require.NotNil(t, changes)
			assert.Empty(t, changes.Additions)
			assert.Equal(t, []string{"obsolete.tf"}, deletionPaths(changes))
		})
	})

	t.Run("a skipped file without any deletion is skipped with a warning as before", func(t *testing.T) {
		withTempGitRepo(t, func(dir string) {
			commitInitial(t, dir, map[string]string{"main.tf": "resource {}\n"})
			writeFile(t, dir, "new-big.bin", overLimitContent)
			writeFile(t, dir, "main.tf", "resource { changed = true }\n")
			runGit(t, dir, "add", "-A")

			changes, err := buildChanges()
			require.NoError(t, err)
			require.NotNil(t, changes)
			assert.Equal(t, []string{"main.tf"}, additionPaths(changes))
		})
	})
}

// TestParseRenames covers the -z name-status format: one record per rename, paths kept verbatim, records with
// another status and an incomplete trailing record ignored.
func TestParseRenames(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want map[string]stagedRename
	}{
		{name: "empty output", out: "", want: map[string]stagedRename{}},
		{
			name: "two renames with scores, paths with spaces",
			out:  "R100\x00old.tf\x00new.tf\x00R037\x00a b.yml\x00.github/a b.yml\x00",
			want: map[string]stagedRename{
				"new.tf":          {oldPath: "old.tf", score: 100},
				".github/a b.yml": {oldPath: "a b.yml", score: 37},
			},
		},
		{
			name: "non-rename status and unparsable score are skipped",
			out:  "M\x00x\x00y\x00Rxx\x00a\x00b\x00R100\x00old\x00new\x00",
			want: map[string]stagedRename{"new": {oldPath: "old", score: 100}},
		},
		{
			name: "incomplete trailing record is ignored",
			out:  "R100\x00old\x00new\x00R100\x00dangling\x00",
			want: map[string]stagedRename{"new": {oldPath: "old", score: 100}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parseRenames(tt.out))
		})
	}
}

// TestDetectStagedRenames_GitError verifies that a git failure (here: not a repository) is returned, not ignored.
func TestDetectStagedRenames_GitError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	t.Chdir(dir)

	renames, err := detectStagedRenames()
	require.Error(t, err)
	assert.Nil(t, renames)
}

// editedWorkflow is ciWorkflow after an edit that keeps about a third of its lines, below git's default rename
// similarity.
const (
	ciWorkflow     = "name: CI\non: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n  b:\n    runs-on: ubuntu-latest\n  c:\n    runs-on: ubuntu-latest\n  d:\n    runs-on: ubuntu-latest\n"
	editedWorkflow = "name: CI\non: push\njobs:\n  lint:\n    runs-on: macos-latest\n    steps: [checkout, setup-go, golangci-lint, cache, upload]\n  test:\n    runs-on: windows-latest\n    steps: [checkout, setup-go, go-test, coverage, report, notify]\n"
)

// TestBuildChanges_WeakPairingWithSkippedFileFails covers a deletion that shares some content with a skipped staged
// file, below git's default rename similarity. It may be a file that was moved and heavily edited (committing the
// deletion alone would remove it from the branch) or an unrelated deletion (withholding it would silently drop it from
// the commit). The two cannot be told apart, so the command fails before submitting and names both paths.
func TestBuildChanges_WeakPairingWithSkippedFileFails(t *testing.T) {
	initTestIO(t)

	tests := []struct {
		name  string
		stage func(t *testing.T, dir string)
	}{
		{
			name: "moved into .github/ and heavily edited",
			stage: func(t *testing.T, dir string) {
				runGit(t, dir, "mv", "ci.yml", ".github/workflows/ci.yml")
				writeFile(t, dir, filepath.Join(".github", "workflows", "ci.yml"), editedWorkflow)
			},
		},
		{
			name: "unrelated deletion and a skipped new file sharing some content",
			stage: func(t *testing.T, dir string) {
				runGit(t, dir, "rm", "ci.yml")
				writeFile(t, dir, filepath.Join(".github", "workflows", "other.yml"), editedWorkflow)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTempGitRepo(t, func(dir string) {
				commitInitial(t, dir, map[string]string{"ci.yml": ciWorkflow, "main.tf": "resource {}\n"})
				require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
				tt.stage(t, dir)
				writeFile(t, dir, "main.tf", "resource { changed = true }\n")
				runGit(t, dir, "add", "-A")

				changes, err := buildChanges()
				require.ErrorIs(t, err, errUtils.ErrAmbiguousSkippedRename)
				assert.Contains(t, err.Error(), "ci.yml -> .github/workflows/")
				assert.Nil(t, changes, "nothing is submitted")
			})
		})
	}
}

// TestBuildChanges_WeakPairingWithCommittedFileSendsBothSides verifies that a weak pairing is harmless when the new
// path is committed: the addition and the deletion are both sent.
func TestBuildChanges_WeakPairingWithCommittedFileSendsBothSides(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"ci.yml": ciWorkflow})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "workflows"), 0o755))
		runGit(t, dir, "mv", "ci.yml", "workflows/ci.yml")
		writeFile(t, dir, filepath.Join("workflows", "ci.yml"), editedWorkflow)
		runGit(t, dir, "add", "-A")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		assert.Equal(t, []string{"workflows/ci.yml"}, additionPaths(changes))
		assert.Equal(t, []string{"ci.yml"}, deletionPaths(changes))
	})
}

// TestBuildChanges_WeakPairingDoesNotExplainDeletion covers a moved and completely rewritten file whose new path is
// skipped, next to a committed new file that shares some content with the old file. Git pairs the old path weakly
// with the committed file, but that pairing must not explain the deletion: the command fails instead of committing
// the deletion while the moved file is skipped.
func TestBuildChanges_WeakPairingDoesNotExplainDeletion(t *testing.T) {
	initTestIO(t)

	oldLines := "a1\na2\na3\na4\na5\na6\na7\na8\na9\na10\n"
	// Shares 3 of its 10 lines with old.tf.
	newLines := "a1\na2\na3\nb4\nb5\nb6\nb7\nb8\nb9\nb10\n"

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"old.tf": oldLines})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
		runGit(t, dir, "mv", "old.tf", ".github/workflows/ci.yml")
		writeFile(t, dir, filepath.Join(".github", "workflows", "ci.yml"), "name: CI\non: push\n")
		writeFile(t, dir, "new.tf", newLines)
		runGit(t, dir, "add", "-A")

		renames, err := detectStagedRenames()
		require.NoError(t, err)
		weak, ok := renames["new.tf"]
		require.True(t, ok, "precondition: git pairs old.tf with new.tf")
		require.Equal(t, "old.tf", weak.oldPath)
		require.False(t, weak.confident(), "precondition: the pairing is below git's default similarity")

		changes, err := buildChanges()
		require.ErrorIs(t, err, errUtils.ErrAmbiguousSkippedRename)
		assert.Contains(t, err.Error(), "skipped: .github/workflows/ci.yml; deleted: old.tf")
		assert.Nil(t, changes, "nothing is submitted")
	})
}
