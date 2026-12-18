package pro

import (
	"bufio"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// encoded returns s base64-encoded, as the commit API receives file contents.
func encoded(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// TestBuildChanges_UploadsStagedNotWorkingTreeContent verifies that the staged version of a file is committed, not
// an unstaged edit made afterwards.
func TestBuildChanges_UploadsStagedNotWorkingTreeContent(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		writeFile(t, dir, "main.tf", "staged\n")
		runGit(t, dir, "add", "main.tf")
		writeFile(t, dir, "main.tf", "unstaged edit\n")

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		require.Len(t, changes.Additions, 1)
		assert.Equal(t, encoded("staged\n"), changes.Additions[0].Contents)
	})
}

// TestBuildChanges_SymlinkedParentDirectoryIsNotFollowed verifies that replacing a staged file's parent directory
// with a symlink to a directory outside the repository cannot upload a file from there: the staged blob is committed.
func TestBuildChanges_SymlinkedParentDirectoryIsNotFollowed(t *testing.T) {
	initTestIO(t)

	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "file.txt"), []byte("secret\n"), 0o600))

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{filepath.Join("sub", "file.txt"): "original\n"})
		writeFile(t, dir, filepath.Join("sub", "file.txt"), "staged\n")
		runGit(t, dir, "add", "-A")

		require.NoError(t, os.RemoveAll(filepath.Join(dir, "sub")))
		symlinkOrSkip(t, outside, filepath.Join(dir, "sub"))

		changes, err := buildChanges()
		require.NoError(t, err)
		require.NotNil(t, changes)
		require.Len(t, changes.Additions, 1)
		assert.Equal(t, "sub/file.txt", changes.Additions[0].Path)
		assert.Equal(t, encoded("staged\n"), changes.Additions[0].Contents)
	})
}

// TestBuildChanges_StagedTypeChangeWinsOverWorkingTree verifies that the staged entry type decides: a file staged as
// a symlink (type change) is skipped even if the working tree holds a regular file again, which is not staged.
func TestBuildChanges_StagedTypeChangeWinsOverWorkingTree(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		commitInitial(t, dir, map[string]string{"config.tf": "regular\n", "target.tf": "target\n"})
		require.NoError(t, os.Remove(filepath.Join(dir, "config.tf")))
		symlinkOrSkip(t, "target.tf", filepath.Join(dir, "config.tf"))
		runGit(t, dir, "add", "-A")

		require.NoError(t, os.Remove(filepath.Join(dir, "config.tf")))
		writeFile(t, dir, "config.tf", "unstaged regular file\n")

		changes, err := buildChanges()
		require.NoError(t, err)
		assert.Nil(t, changes, "the staged symlink is skipped; the unstaged file is not uploaded")
	})
}

// TestCollectStagedContents_OutsideRepository verifies that a git failure reading the index is returned.
func TestCollectStagedContents_OutsideRepository(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	t.Chdir(dir)

	result, err := collectStagedContents([]string{"main.tf"})
	require.ErrorIs(t, err, errUtils.ErrFailedToDetectChanges)
	assert.Nil(t, result)

	blobs, err := readBlobs([]string{"0123456789abcdef0123456789abcdef01234567"}, maxFileSizeBytes)
	require.Error(t, err)
	assert.Nil(t, blobs)
}

// TestParseStagedEntries covers the `git ls-files --stage -z` format, including unresolved conflicts and paths with
// spaces and tabs.
func TestParseStagedEntries(t *testing.T) {
	out := "100644 aaaa 0\tmain.tf\x00" +
		"100755 bbbb 0\tbin/run me.sh\x00" +
		"120000 cccc 0\tlink\x00" +
		"100644 dddd 1\tconflict.tf\x00" +
		"100644 eeee 2\tconflict.tf\x00" +
		"100644 ffff 0\ttab\tname.txt\x00" +
		"garbage\x00" +
		"100644 0\tshort.tf\x00"

	assert.Equal(t, map[string]stagedEntry{
		"main.tf":       {mode: "100644", object: "aaaa"},
		"bin/run me.sh": {mode: "100755", object: "bbbb"},
		"link":          {mode: "120000", object: "cccc"},
		"tab\tname.txt": {mode: "100644", object: "ffff"},
	}, parseStagedEntries(out))
}

// TestParseBatch covers the `git cat-file --batch` stream: contents within the limit, a skipped large blob, and
// malformed output.
func TestParseBatch(t *testing.T) {
	t.Run("reads small blobs and skips large ones", func(t *testing.T) {
		stream := "aaaa blob 3\nabc\nbbbb blob 10\n0123456789\ncccc blob 0\n\n"
		blobs, err := parseBatch(bufio.NewReader(strings.NewReader(stream)), 3, 5)
		require.NoError(t, err)
		require.Len(t, blobs, 3)
		assert.Equal(t, stagedBlob{size: 3, contents: []byte("abc")}, blobs[0])
		assert.Equal(t, stagedBlob{size: 10}, blobs[1], "a blob over the limit has no contents")
		assert.Equal(t, stagedBlob{size: 0, contents: []byte{}}, blobs[2])
	})

	for _, tt := range []struct{ name, stream string }{
		{"missing object", "aaaa missing\n"},
		{"not a blob", "aaaa tree 3\nabc\n"},
		{"bad size", "aaaa blob x\n"},
		{"truncated contents", "aaaa blob 10\nabc"},
		{"truncated large contents", "aaaa blob 100\nabc"},
		{"no header", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			blobs, err := parseBatch(bufio.NewReader(strings.NewReader(tt.stream)), 1, 50)
			require.Error(t, err)
			assert.Nil(t, blobs)
		})
	}
}

// TestCollectStagedContents_MissingBlob verifies that an index entry whose object is missing from the object database
// fails clearly instead of committing partial content.
func TestCollectStagedContents_MissingBlob(t *testing.T) {
	initTestIO(t)

	withTempGitRepo(t, func(dir string) {
		runGit(t, dir, "update-index", "--add", "--info-only", "--cacheinfo", "100644,0123456789abcdef0123456789abcdef01234567,ghost.tf")

		result, err := collectStagedContents([]string{"ghost.tf"})
		require.ErrorIs(t, err, errUtils.ErrFailedToDetectChanges)
		assert.Contains(t, err.Error(), "missing")
		assert.Nil(t, result)
	})
}
