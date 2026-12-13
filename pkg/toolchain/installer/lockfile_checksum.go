package installer

import (
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/verification"
)

const maxMarkerFilenameBytes = 255

// prepareLockChecksum honors the locked digest algorithm even if upstream
// checksum metadata is missing, disabled, or has changed since locking.
// Upstream signature/checksum verification has already completed independently.
func (i *Installer) prepareLockChecksum(tool *registry.Tool, version, path string, result *verification.Result) error {
	if !i.useLockFile {
		return nil
	}
	algorithm := result.ChecksumAlgorithm
	if i.verifyAgainstLock {
		var err error
		algorithm, err = i.lockChecksumAlgorithm(packageLockID(tool), version, algorithm)
		if err != nil {
			return err
		}
	}
	if algorithm == "" {
		algorithm = "sha256"
	}
	checksum, err := verification.DigestFile(path, algorithm)
	if err != nil {
		return err
	}
	result.Checksum, result.ChecksumAlgorithm = checksum, algorithm
	return nil
}

// lockChecksumAlgorithm prefers recorded digest metadata and preserves the upstream
// algorithm when an older entry does not identify a recognizable SHA digest.
func (i *Installer) lockChecksumAlgorithm(toolName, version, fallback string) (string, error) {
	lf, err := loadInstallerLockFile(i.lockFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	tool := lf.Tools[toolName]
	if tool == nil || tool.Versions[version] == nil {
		return fallback, nil
	}
	entry := tool.Versions[version].Platforms[runtime.GOOS+"_"+runtime.GOARCH]
	if entry == nil || entry.Checksum == "" {
		return fallback, nil
	}
	if entry.ChecksumAlgorithm != "" {
		return entry.ChecksumAlgorithm, nil
	}
	return inferLockChecksumAlgorithm(entry.Checksum, fallback), nil
}

// inferLockChecksumAlgorithm recognizes legacy SHA digests by their hex length,
// retaining upstream verification metadata when inference is not possible.
func inferLockChecksumAlgorithm(checksum, fallback string) string {
	switch len(checksum) {
	case sha512.Size * 2:
		return "sha512"
	case sha256.Size * 2:
		return "sha256"
	default:
		return fallback
	}
}

func packageLockID(tool *registry.Tool) string {
	owner, repo := tool.PackageCoordinates()
	return owner + "/" + repo
}

// A process may be cancelled or killed between extracting a verified artifact
// and recording it in this project's lockfile. A sibling marker survives the
// extractor, and prevents retry or execution from mistaking it for a finished install.
func (i *Installer) pendingLockMarker(owner, repo, version string) string {
	dir := i.GetToolDir(owner, repo)
	legacy := fmt.Sprintf("%s.pending-lock-%x", version, sha256.Sum256([]byte(i.lockFilePath)))
	if len(legacy) <= maxMarkerFilenameBytes && !strings.ContainsAny(version, `/\`) {
		path := filepath.Join(dir, legacy)
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return path
		}
	}
	// codeql[go/weak-sensitive-data-hashing] -- hashes the version and lockfile path for a bounded marker filename.
	return filepath.Join(dir, fmt.Sprintf(".pending-lock-%x", sha256.Sum256([]byte(version+"\x00"+i.lockFilePath))))
}

// artifactMarker is shared by every project that can execute this installation.
func (i *Installer) artifactMarker(owner, repo, version string) string {
	return filepath.Join(i.GetToolDir(owner, repo), ".pending-artifact-"+bindingFilename(version))
}

func (i *Installer) beginLockRecord(tool *registry.Tool, version string, result *verification.Result) (string, error) {
	if !i.useLockFile || i.lockFilePath == "" || result == nil || result.Checksum == "" {
		return "", nil
	}
	owner, repo := tool.PackageCoordinates()
	path := i.pendingLockMarker(owner, repo, version)
	return path, createPendingMarker(path)
}

func createPendingMarker(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), defaultMkdirPermissions); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
	}
	marker, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, defaultFileWritePermissions)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
	}
	if err := marker.Close(); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
	}
	return nil
}

func finishLockRecord(path string) error {
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
		}
	}
	return nil
}

func (i *Installer) checkPendingLock(owner, repo, version string) error {
	paths := []string{i.artifactMarker(owner, repo, version)}
	if i.useLockFile && i.lockFilePath != "" {
		paths = append(paths, i.pendingLockMarker(owner, repo, version))
	}
	for _, path := range paths {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf(errUtils.ErrWrapFormat, ErrFileOperation, err)
		}
		return fmt.Errorf("%w: %s/%s@%s has an incomplete installation; retry atmos toolchain install", ErrToolNotFound, owner, repo, version)
	}
	return nil
}
