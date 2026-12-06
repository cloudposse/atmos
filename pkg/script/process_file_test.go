package script

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestOutputFileSwappedForSymlinkLeavesTargetAlone verifies that replacing stdout_file with a
// symbolic link after it was inspected neither changes the link target's permissions nor
// truncates it.
func TestOutputFileSwappedForSymlinkLeavesTargetAlone(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	victim := filepath.Join(dir, "victim")
	require.NoError(t, os.WriteFile(dest, []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(victim, []byte("keep"), 0o644))
	if err := os.Symlink(victim, filepath.Join(dir, "probe")); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	original := afterOutputFileInspected
	t.Cleanup(func() { afterOutputFileInspected = original })
	afterOutputFileInspected = func(path string) {
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Symlink(victim, path))
	}

	_, err := openOutputFile(&OutputFile{Path: dest, Mode: 0o600})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)

	content, err := os.ReadFile(victim)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(content))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(victim)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "the link target's mode must not change")
	}
}

// TestOutputFileTruncatesAndRestrictsExistingFile verifies that an existing destination is
// truncated and given the requested permissions before new output is written.
func TestOutputFileTruncatesAndRestrictsExistingFile(t *testing.T) {
	t.Parallel()
	dest := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.WriteFile(dest, []byte("previous output"), 0o644))

	out, err := openOutputFile(&OutputFile{Path: dest, Mode: 0o600})
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		info, err := out.file.Stat()
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "permissions are applied before writing")
	}
	_, err = out.file.WriteString("new")
	require.NoError(t, err)
	require.NoError(t, out.close())

	content, err := os.ReadFile(dest)
	require.NoError(t, err)
	assert.Equal(t, "new", string(content))
}

// TestOutputFileReopensReadOnlyMode verifies that a read-only final mode does not prevent a
// retry from reopening the file it wrote before.
func TestOutputFileReopensReadOnlyMode(t *testing.T) {
	t.Parallel()
	dest := filepath.Join(t.TempDir(), "out")
	for _, data := range []string{"first run", "retry"} {
		out, err := openOutputFile(&OutputFile{Path: dest, Mode: 0o400})
		require.NoError(t, err)
		_, err = out.file.WriteString(data)
		require.NoError(t, err)
		require.NoError(t, out.close())

		content, err := os.ReadFile(dest)
		require.NoError(t, err)
		assert.Equal(t, data, string(content))
		info, err := os.Stat(dest)
		require.NoError(t, err)
		if runtime.GOOS != "windows" {
			assert.Equal(t, os.FileMode(0o400), info.Mode().Perm())
		}
	}
}
