package pro

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// TestBuildChanges_UnrelatedSkippedAdditionKeepsDeletion verifies that a skipped addition that is not the new path of
// a rename does not affect an unrelated deletion: the deletion is still sent, as before.
func TestBuildChanges_UnrelatedSkippedAdditionKeepsDeletion(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"obsolete.tf": "old\n"})
		runGit(t, dir, "rm", "obsolete.tf")
		writeFile(t, dir, "new-big.bin", overLimitContent)
		runGit(t, dir, "add", "new-big.bin")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		assert.Empty(t, changes.Additions)
		assert.Equal(t, []string{"obsolete.tf"}, deletionPaths(changes))
	})
}

// TestParseRenames covers the -z name-status format: one record per rename, paths kept verbatim, records with
// another status and an incomplete trailing record ignored.
func TestParseRenames(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want map[string]string
	}{
		{name: "empty output", out: "", want: map[string]string{}},
		{
			name: "two renames, paths with spaces",
			out:  "R100\x00old.tf\x00new.tf\x00R087\x00a b.yml\x00.github/a b.yml\x00",
			want: map[string]string{"new.tf": "old.tf", ".github/a b.yml": "a b.yml"},
		},
		{
			name: "non-rename status is skipped",
			out:  "M\x00x\x00y\x00R100\x00old\x00new\x00",
			want: map[string]string{"new": "old"},
		},
		{
			name: "incomplete trailing record is ignored",
			out:  "R100\x00old\x00new\x00R100\x00dangling\x00",
			want: map[string]string{"new": "old"},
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

// TestBuildChanges_SkippedMoveWithEditsKeepsOldFile verifies that a file that was moved and also heavily edited
// (below git's default 50% rename similarity) still keeps its old file when the new path is skipped, instead of being
// committed as a bare deletion.
func TestBuildChanges_SkippedMoveWithEditsKeepsOldFile(t *testing.T) {
	initTestIO(t)

	original := "name: CI\non: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n  b:\n    runs-on: ubuntu-latest\n  c:\n    runs-on: ubuntu-latest\n  d:\n    runs-on: ubuntu-latest\n"
	// About a third of the lines survive the edit.
	edited := "name: CI\non: push\njobs:\n  lint:\n    runs-on: macos-latest\n    steps: [checkout, setup-go, golangci-lint, cache, upload]\n  test:\n    runs-on: windows-latest\n    steps: [checkout, setup-go, go-test, coverage, report, notify]\n"

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"ci.yml": original, "main.tf": "resource {}\n"})
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
		runGit(t, dir, "mv", "ci.yml", ".github/workflows/ci.yml")
		writeFile(t, dir, filepath.Join(".github", "workflows", "ci.yml"), edited)
		writeFile(t, dir, "main.tf", "resource { changed = true }\n")
		runGit(t, dir, "add", "-A")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		assert.Equal(t, []string{"main.tf"}, additionPaths(changes))
		assert.Empty(t, changes.Deletions, "ci.yml is kept because its moved copy is skipped")
	})
}
