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
	// Create a temporary file in the same directory.
	dir := filepath.Dir(filename)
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
		return fmt.Errorf("%w: failed to chmod temp file %s: %v", errUtils.ErrFileOperation, tmpName, err)
	}

	// Root.Rename requests POSIX replacement semantics on Windows, allowing
	// readers of the old file to finish while new opens see the replacement.
	root, err := os.OpenRoot(dir)
	if err != nil {
		os.Remove(tmpName)
		return err
	}
	defer root.Close()
	if err := root.Rename(filepath.Base(tmpName), filepath.Base(filename)); err != nil {
		os.Remove(tmpName) // Clean up temp file.
		return err
	}

	return nil
}
