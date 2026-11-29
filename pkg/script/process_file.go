package script

import (
	"errors"
	"io/fs"
	"os"

	errUtils "github.com/cloudposse/atmos/errors"
)

// OutputFile names a file that receives a child's stdout instead of a capture buffer, so large
// outputs never pass through Atmos memory.
type OutputFile struct {
	// Path is the destination. A symbolic link or a file that is not regular is refused.
	Path string
	// Mode is the permission the file has once it is written. An existing file is changed to it.
	Mode os.FileMode
}

// ownerWrite keeps the destination writable while Atmos writes it, so a read-only mode does not
// prevent a retry from reopening the file.
const ownerWrite = 0o200

// outputFile is an opened OutputFile.
type outputFile struct {
	file *os.File
	mode os.FileMode
}

// openOutputFile creates or truncates a stdout destination. An existing file gets the requested
// permissions before it is truncated, so new output never lands in a file that others can read.
// Symbolic links are refused, also when one replaces the file while it is opened.
func openOutputFile(spec *OutputFile) (*outputFile, error) {
	mode := spec.Mode.Perm()
	info, err := os.Lstat(spec.Path)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s is a symbolic link", spec.Path)
	case err == nil && !info.Mode().IsRegular():
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s is not a regular file", spec.Path)
	case err == nil:
		if err := os.Chmod(spec.Path, mode|ownerWrite); err != nil {
			return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s: cannot set its permissions: %s", spec.Path, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be inspected: %s", spec.Path, err)
	}
	file, err := os.OpenFile(spec.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|noFollowFlag, mode|ownerWrite)
	if err != nil {
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be opened: %s", spec.Path, err)
	}
	return &outputFile{file: file, mode: mode}, nil
}

// close applies the requested permissions and closes the file.
func (o *outputFile) close() error {
	chmodErr := o.file.Chmod(o.mode)
	if err := o.file.Close(); err != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be written: %s", o.file.Name(), err)
	}
	if chmodErr != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, chmodErr, "stdout_file %s: cannot set its permissions: %s", o.file.Name(), chmodErr)
	}
	return nil
}

// openInputFile opens a stdin source. A missing file or a directory is refused.
func openInputFile(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdin_file %s cannot be opened: %s", path, err)
	}
	info, err := file.Stat()
	if err == nil && info.IsDir() {
		err = serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdin_file %s is a directory", path)
	} else if err != nil {
		err = serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdin_file %s cannot be inspected: %s", path, err)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
