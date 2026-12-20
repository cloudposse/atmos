package source

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
)

// Preserve selected directories even when they have no files. Journal only
// new directories so a rollback never removes an existing local directory.
func (p *sourcePublication) publishDirectories() error {
	if p.policy != verifiedCheckout {
		return nil
	}
	return filepath.WalkDir(p.stage, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%w: walk staged checkout directories: %w", errUtils.ErrSourceCopyFailed, err)
		}
		if !entry.IsDir() || path == p.stage {
			return nil
		}
		rel, err := filepath.Rel(p.stage, path)
		if err != nil {
			return fmt.Errorf("%w: resolve staged checkout directory: %w", errUtils.ErrSourceCopyFailed, err)
		}
		if err := rejectSourceSymlinkAncestors(p.target, filepath.Join(rel, "child")); err != nil {
			return err
		}
		return p.ensureDirectory(filepath.Join(p.target, rel))
	})
}

// ValidateGeneratedPaths checks the entire generation plan before the
// generator writes its first file. Source files and receipts are protected.
func ValidateGeneratedPaths(root, dir string, names []string) error {
	defer perf.Track(nil, "source.ValidateGeneratedPaths")()

	if len(names) == 0 {
		return nil
	}
	inventory, err := generationInventory(root)
	if err != nil {
		return err
	}
	inventory.Files = append(inventory.Files, sharedReceipt, workdirReceipt, sourceFilesManifest, workdir.WorkdirMetadataFile, workdirReceipt+".lock", workdir.WorkdirMetadataFile+".lock")
	for _, name := range names {
		path := filepath.Join(dir, name)
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(name) || !safeSourceRelative(filepath.ToSlash(rel)) {
			return fmt.Errorf("%w: unsafe generated path %s", errUtils.ErrFileOperation, name)
		}
		if err := rejectSourceSymlinkAncestors(root, rel); err != nil {
			return err
		}
		if err := checkGeneratedFile(root, rel, inventory.Files); err != nil {
			return err
		}
	}
	return nil
}

func checkGeneratedFile(root, rel string, protected []string) error {
	info, err := os.Lstat(filepath.Join(root, rel))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("%w: inspect generated path %s: %w", errUtils.ErrFileOperation, rel, err)
	}
	if info != nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%w: invalid generated destination %s", errUtils.ErrFileOperation, rel)
	}
	for _, name := range protected {
		if generatedConflict(root, filepath.ToSlash(rel), name, info) {
			return fmt.Errorf("%w: generated path conflicts with source or Atmos receipt %s", errUtils.ErrFileOperation, rel)
		}
	}
	return nil
}

func generatedConflict(root, rel, name string, info fs.FileInfo) bool {
	path, owned := strings.ToLower(rel), strings.ToLower(name)
	if path == owned || strings.HasPrefix(path, owned+"/") || strings.HasPrefix(owned, path+"/") {
		return true
	}
	if info == nil {
		return false
	}
	original, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
	return err == nil && os.SameFile(info, original)
}

func generationInventory(root string) (sourceFiles, error) {
	if err := rejectSourceSymlinkAncestors(root, sourceFilesManifest); err != nil {
		return sourceFiles{}, err
	}
	info, err := os.Lstat(filepath.Join(root, sourceFilesManifest))
	if err != nil {
		return sourceFiles{}, fmt.Errorf("%w: inspect source inventory: %w", errUtils.ErrFileOperation, err)
	}
	if !info.Mode().IsRegular() {
		return sourceFiles{}, fmt.Errorf("%w: cannot verify source inventory before generation", errUtils.ErrFileOperation)
	}
	return readSourceInventory(root)
}

// InventoryFiles returns validated slash-separated paths relative to the checkout.
// A missing inventory proves no ownership.
func InventoryFiles(root string) ([]string, error) {
	defer perf.Track(nil, "source.InventoryFiles")()
	inventory, err := readSourceInventory(root)
	return inventory.Files, err
}
