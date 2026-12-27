package clean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// DeletePath deletes the specified file or folder with a checkmark or xmark.
func DeletePath(fullPath string, objectName string) error {
	defer perf.Track(nil, "clean.DeletePath")()

	// Normalize path separators to forward slashes for consistent output across platforms.
	normalizedObjectName := filepath.ToSlash(objectName)

	fileInfo, err := os.Lstat(fullPath)
	if os.IsNotExist(err) {
		ui.Errorf("Cannot delete %s: path does not exist", normalizedObjectName)
		return err
	}
	if err != nil {
		ui.Errorf("Cannot delete %s: %v", normalizedObjectName, err)
		return fmt.Errorf("%w %s: %w: %w",
			errUtils.ErrCleanDeletePath, normalizedObjectName, errUtils.ErrCleanInspectPath, err)
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", errUtils.ErrRefuseDeleteSymbolicLink, normalizedObjectName)
	}
	// Proceed with deletion.
	err = os.RemoveAll(fullPath)
	if err != nil {
		ui.Errorf("Error deleting %s", normalizedObjectName)
		return err
	}
	ui.Successf("Deleted %s", normalizedObjectName)
	return nil
}

// deletePath deletes one path; tests replace it to simulate a deletion failure.
var deletePath = DeletePath

// deleteFolders handles the deletion of the specified folders and files. It returns the
// deletions that failed, joined, so the clean command does not report success while a
// collected file is left behind.
//
//nolint:gocognit,revive // complexity is inherent in iterating directories/files with error handling and reporting
func deleteFolders(folders []Directory, relativePath string, atmosConfig *schema.AtmosConfiguration) error {
	var errs []error
	for _, folder := range folders {
		for _, file := range folder.Files {
			fileRel, err := getRelativePath(atmosConfig.BasePath, file.FullPath)
			if err != nil {
				log.Debug("Failed to get relative path", "path", file.FullPath, "error", err)
				fileRel = filepath.Join(relativePath, file.Name)
			}
			objectName := fileRel
			if file.IsDir {
				objectName = fileRel + "/"
			}
			if err := deleteCollectedPath(file.FullPath, objectName); err != nil {
				errs = append(errs, fmt.Errorf("%w %s: %w", ErrDeletePath, filepath.ToSlash(fileRel), err))
			}
		}
	}
	// Check if the folder is empty by using the os.ReadDir function.
	for _, folder := range folders {
		entries, err := os.ReadDir(folder.FullPath)
		if err == nil && len(entries) == 0 {
			if err := os.Remove(folder.FullPath); err != nil {
				log.Debug("Error removing directory", "path", folder.FullPath, "error", err)
			}
		}
	}
	return errors.Join(errs...)
}

// deleteCollectedPath deletes one collected path. A path that is already gone counts as
// deleted: it was removed with a parent folder earlier in the same clean (for example, a stack
// folder under terraform.tfstate.d). A collected path that is itself a symbolic link is not
// deleted: it is skipped with a warning. A path that disappears between the check and the
// deletion also counts as deleted. Any other failure, including a path that cannot be inspected
// (ErrCleanInspectPath), is returned.
func deleteCollectedPath(fullPath, objectName string) error {
	// The path was collected under the component folder; TF_DATA_DIR is checked by IsValidDataDir.
	_, statErr := os.Lstat(fullPath) //nolint:gosec // Existence check on a path this command collected.
	if errors.Is(statErr, fs.ErrNotExist) {
		return nil
	}
	if statErr != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrCleanInspectPath, statErr)
	}
	err := deletePath(fullPath, objectName)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Removed by something else between the check above and the deletion.
		return nil
	case errors.Is(err, errUtils.ErrRefuseDeleteSymbolicLink):
		ui.Warningf("Skipped %s: refusing to delete a symbolic link", filepath.ToSlash(objectName))
		return nil
	}
	return err
}

// handleTFDataDir handles the deletion of the TF_DATA_DIR if specified, and returns a
// deletion failure.
func handleTFDataDir(componentPath string, relativePath string) error {
	tfDataDir := os.Getenv(EnvTFDataDir) //nolint:forbidigo // TF_DATA_DIR is a Terraform runtime env var, not an Atmos config option.
	if tfDataDir == "" {
		return nil
	}
	if err := IsValidDataDir(tfDataDir); err != nil {
		log.Debug("Error validating TF_DATA_DIR", "error", err)
		return nil
	}
	if _, err := os.Stat(filepath.Join(componentPath, tfDataDir)); os.IsNotExist(err) {
		log.Debug("TF_DATA_DIR does not exist", EnvTFDataDir, tfDataDir, "error", err)
		return nil
	}
	objectName := filepath.Join(relativePath, tfDataDir)
	if err := deleteCollectedPath(filepath.Join(componentPath, tfDataDir), objectName); err != nil {
		return fmt.Errorf("%w %s: %w", ErrDeletePath, filepath.ToSlash(objectName), err)
	}
	return nil
}

// executeCleanDeletion performs the actual deletion of folders and returns every deletion
// that failed, joined.
func executeCleanDeletion(folders []Directory, tfDataDirFolders []Directory, relativePath string, atmosConfig *schema.AtmosConfiguration) error {
	errs := []error{deleteFolders(folders, relativePath, atmosConfig)}
	for _, tfDataDirFolder := range tfDataDirFolders {
		errs = append(errs, handleTFDataDir(tfDataDirFolder.FullPath, relativePath))
	}
	return errors.Join(errs...)
}
