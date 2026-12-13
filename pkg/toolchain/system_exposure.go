package toolchain

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/hashfile"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const rootDirectoryEntry = "."

// Keep cache operations below the configured XDG directory, even if an
// individual cache entry has been replaced with a symbolic link or junction.
func windowsSystemBinaryDir(binary, key string) (string, error) {
	dir, err := xdg.GetXDGCacheDir("", privateSystemDirMode)
	if err != nil {
		return "", err
	}
	base, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer base.Close()
	bins, err := openExposureDir(base, "system-bin")
	if err != nil {
		return "", err
	}
	defer bins.Close()
	cache, err := openExposureDir(bins, key)
	if err != nil {
		return "", err
	}
	defer cache.Close()
	return windowsBinaryDir(binary, cache)
}

func openExposureDir(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, privateSystemDirMode); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return openPublishedDir(parent, name)
}

func openPublishedDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: unexpected executable cache directory %s", ErrFileOperation, name)
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(rootDirectoryEntry)
	if err == nil && os.SameFile(info, opened) {
		return dir, nil
	}
	dir.Close()
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: cache directory changed while opening %s", ErrFileOperation, name)
}

// The selected host executable may itself be a package-manager symlink.
// Resolve it before anchoring the open at its containing directory.
func openSelectedBinary(path string) (*os.File, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openRegularBinary(root, filepath.Base(resolved))
}

func sameBinaryFile(a, b string) bool {
	left, err := openSelectedBinary(a)
	if err != nil {
		return false
	}
	defer left.Close()
	right, err := openSelectedBinary(b)
	if err != nil {
		return false
	}
	defer right.Close()
	return sameOpenBinary(left, right)
}

func sameOpenBinary(a, b *os.File) bool {
	left, err := a.Stat()
	if err != nil || !left.Mode().IsRegular() {
		return false
	}
	right, err := b.Stat()
	return err == nil && os.SameFile(left, right)
}

// Prefer a hard link on the same volume. Reuse it only while it still names
// the selected file, since package upgrades can replace the source inode.
func windowsBinaryDir(binary string, cache *os.Root) (string, error) {
	name := filepath.Base(binary)
	if err := systempackages.ValidateBinaryName(name); err != nil {
		return "", err
	}
	source, err := openSelectedBinary(binary)
	if err != nil {
		return "", err
	}
	defer source.Close()
	directory, err := cache.Open(rootDirectoryEntry)
	if err != nil {
		return "", err
	}
	defer directory.Close()
	err = linkExposureBinary(source, directory, name)
	if err == nil || errors.Is(err, os.ErrExist) {
		existing, openErr := openRegularBinary(cache, name)
		if openErr == nil {
			defer existing.Close()
			if sameOpenBinary(source, existing) {
				return exposureDirPath(cache)
			}
		}
	}
	return copyWindowsExposure(source, cache, name)
}

// The caller adds a directory name to PATH. Confirm it still addresses the
// directory handle used to publish and verify the executable.
func exposureDirPath(dir *os.Root) (string, error) {
	pinned, err := dir.Stat(rootDirectoryEntry)
	if err != nil {
		return "", err
	}
	current, err := os.OpenRoot(dir.Name())
	if err != nil {
		return "", err
	}
	defer current.Close()
	named, err := current.Stat(rootDirectoryEntry)
	if err != nil {
		return "", err
	}
	if !os.SameFile(pinned, named) {
		return "", fmt.Errorf("%w: executable cache directory changed: %s", ErrFileOperation, dir.Name())
	}
	return dir.Name(), nil
}

func openRegularBinary(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: unexpected executable file %s", ErrFileOperation, name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err == nil && os.SameFile(info, opened) {
		return file, nil
	}
	file.Close()
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: executable changed while opening %s", ErrFileOperation, name)
}

func copyWindowsExposure(source *os.File, cache *os.Root, name string) (string, error) {
	digest, err := hashfile.HashNamedFile(name, source)
	if err != nil {
		return "", err
	}
	info, err := cache.Lstat(digest)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := publishWindowsExposure(source, cache, name, digest); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", fmt.Errorf("%w: unexpected executable cache directory %s", ErrFileOperation, digest)
	}
	release, err := openPublishedDir(cache, digest)
	if err != nil {
		return "", err
	}
	defer release.Close()
	file, err := openRegularBinary(release, name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := verifyExposureFile(name, digest, file); err != nil {
		return "", err
	}
	return exposureDirPath(release)
}

func verifyExposureFile(name, digest string, file *os.File) error {
	got, err := hashfile.HashNamedFile(name, file)
	if err != nil {
		return err
	}
	if got != digest {
		return fmt.Errorf("%w: unexpected executable content in %s", ErrFileOperation, file.Name())
	}
	return nil
}

func publishWindowsExposure(source *os.File, cache *os.Root, name, digest string) (err error) {
	stage := ".expose-" + rand.Text()
	if err := cache.Mkdir(stage, privateSystemDirMode); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cache.RemoveAll(stage)) }()
	staged, err := cache.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, cacheFilePermissions)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(staged, source)
	if copyErr == nil {
		copyErr = verifyExposureFile(name, digest, staged)
	}
	if err := errors.Join(copyErr, staged.Close()); err != nil {
		return err
	}
	if err := cache.Rename(stage, digest); err != nil {
		// A competing publisher may have installed the same content. The caller
		// verifies the winning directory and its file before exposing it.
		if info, statErr := cache.Lstat(digest); statErr != nil || !info.IsDir() {
			return err
		}
	}
	return nil
}
