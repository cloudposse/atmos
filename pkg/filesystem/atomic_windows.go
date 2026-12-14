//go:build windows

package filesystem

import (
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
)

// WriteFileAtomicWindows replaces the destination with a completed sibling file.
func WriteFileAtomicWindows(filename string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(filename)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("%w: open directory %s: %w", errUtils.ErrFileOperation, dir, err)
	}
	defer root.Close()

	// Create a temporary file in the same directory.
	tmpFile, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()

	// Clean up temporary file on error.
	defer func() {
		if tmpFile != nil {
			tmpFile.Close()
			os.Remove(tmpName)
		}
	}()

	// Write data to temporary file.
	if _, err := tmpFile.Write(data); err != nil {
		return err
	}

	// Close the temporary file before renaming.
	if err := tmpFile.Close(); err != nil {
		return err
	}
	tmpFile = nil // Mark as closed for defer cleanup.

	// Apply the requested permissions to the temporary file.
	// Treat chmod failures as fatal to ensure files have correct permissions.
	if err := os.Chmod(tmpName, perm); err != nil {
		os.Remove(tmpName) // Clean up temp file.
		return fmt.Errorf("%w: failed to chmod temp file %s: %w", errUtils.ErrFileOperation, tmpName, err)
	}

	// Root.Rename requests POSIX replacement semantics on Windows, allowing
	// readers of the old file to finish while new opens see the replacement.
	if err := replaceWindowsFile(root, filepath.Base(tmpName), filepath.Base(filename)); err != nil {
		os.Remove(tmpName) // Clean up temp file.
		return fmt.Errorf("%w: replace %s: %w", errUtils.ErrFileOperation, filename, err)
	}

	return nil
}
