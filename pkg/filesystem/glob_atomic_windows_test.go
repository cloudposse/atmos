//go:build windows

package filesystem

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestWriteFileAtomicWindows_Create verifies that WriteFileAtomicWindows creates a new file.
func TestWriteFileAtomicWindows_Create(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "new-file.txt")
	content := []byte("hello windows atomic create")

	err := WriteFileAtomicWindows(filePath, content, 0o644)
	require.NoError(t, err, "WriteFileAtomicWindows should create a new file")

	got, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, content, got)
}

// TestWriteFileAtomicWindows_Overwrite verifies that WriteFileAtomicWindows overwrites an
// existing file atomically.
func TestWriteFileAtomicWindows_Overwrite(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "existing-file.txt")

	// Write initial content.
	require.NoError(t, os.WriteFile(filePath, []byte("initial content"), 0o644))

	newContent := []byte("overwritten content via WriteFileAtomicWindows")
	err := WriteFileAtomicWindows(filePath, newContent, 0o644)
	require.NoError(t, err, "WriteFileAtomicWindows should overwrite an existing file")

	got, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, newContent, got, "file must contain new content after overwrite")
}

func TestWriteFileAtomicWindowsReadOnlyDestination(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "destination")
	alias := filepath.Join(dir, "original")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
	require.NoError(t, os.Link(target, alias))
	require.NoError(t, os.Chmod(target, 0o444))

	require.NoError(t, WriteFileAtomicWindows(target, []byte("new"), 0o600))
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(content))
	original, err := os.ReadFile(alias)
	require.NoError(t, err)
	require.Equal(t, "old", string(original))
	info, err := os.Stat(alias)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o444), info.Mode().Perm())
}

func TestWriteFileAtomicWindowsReadOnlyReplacementFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "destination")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o444))
	path, err := windows.UTF16PtrFromString(target)
	require.NoError(t, err)
	// This reader denies delete sharing, so the kernel must refuse replacement.
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	require.NoError(t, err)
	defer windows.CloseHandle(handle)
	require.Error(t, WriteFileAtomicWindows(target, []byte("new"), 0o600))

	original, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "old", string(original))
	info, err := os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o444), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestWriteFileAtomicWindowsMissingParent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	err := WriteFileAtomicWindows(filepath.Join(dir, "destination"), nil, 0o600)
	require.ErrorIs(t, err, errUtils.ErrFileOperation)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, dir)
}

// TestWriteFileAtomicWindows_RepeatedReplacement checks successive writes to the same destination.
func TestWriteFileAtomicWindows_RepeatedReplacement(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "replace-me.txt")

	// Create a non-empty existing file.
	require.NoError(t, os.WriteFile(filePath, []byte("old data"), 0o644))

	// Overwrite multiple times to exercise successive replacements.
	for i := range 3 {
		content := []byte("iteration " + string(rune('0'+i)))
		err := WriteFileAtomicWindows(filePath, content, 0o644)
		require.NoError(t, err)

		got, err := os.ReadFile(filePath)
		require.NoError(t, err)
		assert.Equal(t, content, got)
	}
}

// TestWriteFileAtomicWindows_ModePreserved verifies that WriteFileAtomicWindows sets the
// requested file permissions on the written file.
//
// On Windows, Go maps permission modes to either writable (0o666) or read-only (0o444).
// Any mode that includes write bits (e.g., 0o644) is stored as 0o666; modes without
// write bits (e.g., 0o444) are stored as 0o444.  This test verifies that a writable
// mode is correctly reflected after the write.
func TestWriteFileAtomicWindows_ModePreserved(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "mode-check.txt")

	err := WriteFileAtomicWindows(filePath, []byte("content"), 0o644)
	require.NoError(t, err, "WriteFileAtomicWindows should succeed")

	info, err := os.Stat(filePath)
	require.NoError(t, err)
	// Windows maps any mode with write bits (0o644) to 0o666 (fully writable).
	// Only read-only modes (0o444) survive the round-trip as-is on Windows.
	assert.Equal(t, os.FileMode(0o666), info.Mode().Perm(), "file should be writable (0o666) on Windows when mode 0o644 is requested")
}

func TestWriteFileAtomicWindowsRejectsDirectoryDestination(t *testing.T) {
	for _, content := range []string{"", "keep existing contents"} {
		t.Run(map[bool]string{true: "empty", false: "nonempty"}[content == ""], func(t *testing.T) {
			parent := t.TempDir()
			target := filepath.Join(parent, "destination")
			require.NoError(t, os.Mkdir(target, 0o700))
			if content != "" {
				require.NoError(t, os.WriteFile(filepath.Join(target, "sentinel"), []byte(content), 0o600))
			}
			require.Error(t, WriteFileAtomicWindows(target, []byte("replacement"), 0o600))
			info, err := os.Stat(target)
			require.NoError(t, err)
			require.True(t, info.IsDir(), "file writes must not remove an existing directory")
			if content != "" {
				actual, err := os.ReadFile(filepath.Join(target, "sentinel"))
				require.NoError(t, err)
				require.Equal(t, content, string(actual))
			}
			remaining, err := os.ReadDir(parent)
			require.NoError(t, err)
			require.Len(t, remaining, 1, "failed writes must remove their staging file")
		})
	}
}

// Keep a read handle open with delete sharing, as a scanner or another selector reader can do.
func TestWindowsReplacementPreservesLivePointer(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "selector.latest")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
	path, err := windows.UTF16PtrFromString(target)
	require.NoError(t, err)
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	require.NoError(t, err)
	defer windows.CloseHandle(handle)
	done := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			body, err := os.ReadFile(target)
			if errors.Is(err, os.ErrNotExist) {
				done <- fmt.Errorf("%w: read selector %q: %w", errUtils.ErrFileOperation, body, err)
				return
			}
			if err == nil && string(body) != "old" && string(body) != "new" {
				done <- fmt.Errorf("%w: incomplete selector %q", errUtils.ErrFileOperation, body)
				return
			}
		}
	}()
	var committed bool
	for range 250 {
		if err := WriteFileAtomicWindows(target, []byte("new"), 0o600); err == nil {
			committed = true
		}
	}
	close(stop)
	require.NoError(t, <-done)
	require.True(t, committed)
	body, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(body))
}
