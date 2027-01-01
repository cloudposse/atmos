package filesystem

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// WriteFileAtomicInRoot creates a relative file exclusively or, with Overwrite,
// atomically replaces a regular file. Parents must exist. Directory links may
// resolve inside the root but a destination link is never followed.
func WriteFileAtomicInRoot(dir, name string, data []byte, options WriteOptions) error {
	defer perf.Track(nil, "filesystem.WriteFileAtomicInRoot")()
	_, leaf := filepath.Split(name)
	if !filepath.IsLocal(name) || leaf == "" || leaf == "." || leaf == ".." {
		return fmt.Errorf("%w: expected a relative file path under root, got %q: %w", errUtils.ErrWriteFile, name, fs.ErrInvalid)
	}
	root, err := openOutputRoot(dir, name)
	if err != nil {
		return err
	}
	defer root.Close()
	parent, _ := filepath.Split(root.target)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("%w: parent directory must exist: %w", errUtils.ErrWriteFile, err)
	}
	relative, err := localOutput(root.base, resolved)
	if err != nil {
		return err
	}
	// Pin the parent for staging, cleanup and rename, including during concurrent changes.
	dest, err := root.OpenRoot(relative)
	if err != nil {
		return fmt.Errorf("%w: open parent directory: %w", errUtils.ErrWriteFile, err)
	}
	defer dest.Close()
	if err := writeRootedLeaf(dest, leaf, data, options); err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrWriteFile, err)
	}
	return nil
}

func writeRootedLeaf(dir *os.Root, leaf string, data []byte, options WriteOptions) error {
	if !options.Overwrite {
		return createRootedFile(dir, leaf, data, options.Mode, false)
	}
	info, err := dir.Lstat(leaf)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("destination must be a regular file: %w", fs.ErrInvalid)
		}
		options.Mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	temp := ".atmos-" + rand.Text()
	if err := createRootedFile(dir, temp, data, options.Mode, info != nil); err != nil {
		return err
	}
	if err := replaceRootedFile(dir, temp, leaf); err != nil {
		return errors.Join(err, dir.Remove(temp))
	}
	return nil
}

func createRootedFile(dir *os.Root, name string, data []byte, mode fs.FileMode, preserveMode bool) error {
	file, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	// Restore existing permissions even when the process umask is more restrictive.
	if preserveMode {
		err = file.Chmod(mode)
	}
	if err == nil {
		_, err = file.Write(data)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, dir.Remove(name))
	}
	return nil
}
