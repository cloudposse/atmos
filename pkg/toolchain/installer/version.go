package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	log "github.com/charmbracelet/log"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/perf"
)

// CreateLatestFile creates a "latest" file that contains a pointer to the actual version.
func (i *Installer) CreateLatestFile(owner, repo, version string) error {
	defer perf.Track(nil, "toolchain.WriteSymlink")()

	return i.CreateLatestFileContext(context.Background(), owner, repo, version)
}

// CreateLatestFileContext stores the latest pointer while honoring cancellation during lock acquisition.
func (i *Installer) CreateLatestFileContext(ctx context.Context, owner, repo, version string) error {
	defer perf.Track(nil, "installer.Installer.CreateLatestFileContext")()
	latestDir := i.GetToolDir(owner, repo)
	latestFilePath := filepath.Join(latestDir, "latest")
	if err := os.MkdirAll(latestDir, defaultMkdirPermissions); err != nil {
		return fmt.Errorf("%w: failed to create latest directory: %w", ErrFileOperation, err)
	}
	lock := filelock.New(latestFilePath + ".lock")
	if err := lock.WithExclusive(ctx, func() error {
		if err := os.MkdirAll(latestDir, defaultMkdirPermissions); err != nil {
			return fmt.Errorf("%w: failed to create latest directory: %w", ErrFileOperation, err)
		}
		dir, err := os.OpenRoot(latestDir)
		if err != nil {
			return fmt.Errorf("%w: failed to open latest directory: %w", ErrFileOperation, err)
		}
		defer dir.Close()
		return i.writeLatestPointers(ctx, dir, InstalledToolVersion{owner, repo, version})
	}); err != nil {
		return err
	}

	log.Debug("Created latest file", "path", latestFilePath, "version", version)
	return nil
}

// writeLatestPointers runs under the repository lock. Restore the prior repository
// pointer before releasing that lock if the selector cannot be published.
func (i *Installer) writeLatestPointers(ctx context.Context, dir *os.Root, actual InstalledToolVersion) error {
	if i.selectedCatalog == nil || i.selectedCatalog.Type != miseRegistryType {
		return writeLatestFile(dir, []byte(actual.Version))
	}

	previous, readErr := dir.ReadFile(latestSelector)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("%w: failed to read previous latest file: %w", ErrFileOperation, readErr)
	}
	if err := writeLatestFile(dir, []byte(actual.Version)); err != nil {
		return err
	}
	if err := i.storeSelectorLatest(ctx, i.selectedSpec, actual, false); err != nil {
		var restoreErr error
		if readErr == nil {
			restoreErr = writeLatestFile(dir, previous)
		} else {
			restoreErr = dir.Remove(latestSelector)
		}
		if restoreErr != nil {
			return errors.Join(err, fmt.Errorf("%w: failed to restore latest file: %w", ErrFileOperation, restoreErr))
		}
		return err
	}
	return nil
}

func writeLatestFile(dir *os.Root, data []byte) error {
	if err := dir.WriteFile(latestSelector, data, defaultFileWritePermissions); err != nil {
		return fmt.Errorf("%w: failed to write latest file: %w", ErrFileOperation, err)
	}
	return nil
}

// ReadLatestFile reads the version from a "latest" file.
func (i *Installer) ReadLatestFile(owner, repo string) (string, error) {
	defer perf.Track(nil, "toolchain.Installer.ReadLatestFile")()

	return i.readLatestFile(context.Background(), owner, repo)
}

func (i *Installer) readLatestFile(ctx context.Context, owner, repo string) (string, error) {
	latestFilePath := filepath.Join(i.GetToolDir(owner, repo), "latest")
	if err := os.MkdirAll(filepath.Dir(latestFilePath), defaultMkdirPermissions); err != nil {
		return "", fmt.Errorf("%w: failed to create latest directory: %w", ErrFileOperation, err)
	}

	var version string
	err := filelock.New(latestFilePath+".lock").WithShared(ctx, func() error {
		data, err := os.ReadFile(latestFilePath)
		if err != nil {
			return fmt.Errorf("%w: failed to read latest file: %w", ErrFileOperation, err)
		}
		version = strings.TrimSpace(string(data))
		if version == "" {
			return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, errUtils.ErrLatestFileEmpty)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return version, nil
}

// GetResolver returns the tool resolver used by this installer.
func (i *Installer) GetResolver() ToolResolver {
	defer perf.Track(nil, "toolchain.GetResolver")()

	return i.resolver
}

// ListInstalledVersions returns a list of installed versions for a specific tool.
func (i *Installer) ListInstalledVersions(owner, repo string) ([]string, error) {
	defer perf.Track(nil, "toolchain.ListInstalledVersions")()

	toolDir := i.GetToolDir(owner, repo)

	// Check if the tool directory exists.
	if _, err := os.Stat(toolDir); os.IsNotExist(err) {
		return []string{}, nil
	}

	entries, err := os.ReadDir(toolDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read tool directory %s: %w", toolDir, err)
	}

	var versions []string
	for _, entry := range entries {
		// Only include directories that are not "latest" (which is a file pointer).
		if entry.IsDir() {
			versions = append(versions, entry.Name())
		}
	}
	return versions, nil
}

// InstalledTool represents a tool found in the install directory with its versions.
type InstalledTool struct {
	Owner    string
	Repo     string
	Versions []string
}

// ListAllInstalledTools scans the install directory and returns all installed tools.
// It walks two levels deep: binDir/{owner}/{repo}/ and collects version directories.
func (i *Installer) ListAllInstalledTools() ([]InstalledTool, error) {
	defer perf.Track(nil, "toolchain.ListAllInstalledTools")()

	if _, err := os.Stat(i.binDir); os.IsNotExist(err) {
		return nil, nil
	}

	ownerEntries, err := os.ReadDir(i.binDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read install directory %s: %w", i.binDir, err)
	}

	var tools []InstalledTool
	for _, ownerEntry := range ownerEntries {
		if !ownerEntry.IsDir() {
			continue
		}
		owner := ownerEntry.Name()
		ownerDir := filepath.Join(i.binDir, owner)

		repoEntries, err := os.ReadDir(ownerDir)
		if err != nil {
			continue
		}

		for _, repoEntry := range repoEntries {
			if !repoEntry.IsDir() {
				continue
			}
			repo := strings.ReplaceAll(repoEntry.Name(), "%2F", "/")

			versions, err := i.ListInstalledVersions(owner, repo)
			if err != nil || len(versions) == 0 {
				continue
			}

			tools = append(tools, InstalledTool{
				Owner:    owner,
				Repo:     repo,
				Versions: versions,
			})
		}
	}

	return tools, nil
}
