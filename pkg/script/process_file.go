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

// afterOutputFileInspected runs between the path check and the open. Tests replace it to swap the
// destination in that window, a race too narrow to reproduce on demand.
var afterOutputFileInspected = func(string) {}

// openOutputFile creates or truncates a stdout destination. The file is opened without
// truncation, confirmed to be the regular file the path names, given the requested permissions
// through its descriptor, and only then truncated, so new output never lands in a file that
// others can read and a link swapped in after the check never has its target changed.
func openOutputFile(spec *OutputFile) (*outputFile, error) {
	mode := spec.Mode.Perm()
	info, err := os.Lstat(spec.Path)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s is a symbolic link", spec.Path)
	case err == nil && !info.Mode().IsRegular():
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s is not a regular file", spec.Path)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be inspected: %s", spec.Path, err)
	}
	afterOutputFileInspected(spec.Path)
	file, err := openOutputDescriptor(spec.Path, mode)
	if err != nil {
		return nil, err
	}
	if err := prepareOutputDescriptor(file, spec.Path, mode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &outputFile{file: file, mode: mode}, nil
}

// openOutputDescriptor opens the destination for writing without truncating it. A file left
// read-only by an earlier run is made owner-writable through a read descriptor first, so a
// retry can reopen it; the write descriptor must name that same file.
func openOutputDescriptor(path string, mode os.FileMode) (*os.File, error) {
	const flags = os.O_WRONLY | os.O_CREATE | noFollowFlag | nonBlockFlag
	file, err := os.OpenFile(path, flags, mode|ownerWrite)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return file, openOutputError(path, err)
	}
	probe, probeErr := os.OpenFile(path, os.O_RDONLY|noFollowFlag|nonBlockFlag, 0)
	if probeErr != nil {
		return nil, openOutputError(path, err)
	}
	defer func() { _ = probe.Close() }()
	if err := prepareOutputPermissions(probe, path, mode); err != nil {
		return nil, err
	}
	file, err = os.OpenFile(path, flags, mode|ownerWrite)
	if err != nil {
		return nil, openOutputError(path, err)
	}
	if !sameOpenFile(file, probe) {
		_ = file.Close()
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s was replaced while it was opened", path)
	}
	return file, nil
}

func openOutputError(path string, err error) error {
	if err == nil {
		return nil
	}
	return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be opened: %s", path, err)
}

// prepareOutputDescriptor checks the opened file, applies the permissions, and truncates it.
func prepareOutputDescriptor(file *os.File, path string, mode os.FileMode) error {
	if err := prepareOutputPermissions(file, path, mode); err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be truncated: %s", path, err)
	}
	return nil
}

// prepareOutputPermissions confirms that file is the regular file path names, not a link target
// or a special file swapped in after the path check, and sets its permissions via the descriptor.
func prepareOutputPermissions(file *os.File, path string, mode os.FileMode) error {
	opened, err := file.Stat()
	if err != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s cannot be inspected: %s", path, err)
	}
	if !opened.Mode().IsRegular() {
		return serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdout_file %s is not a regular file", path)
	}
	named, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, named) {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s was replaced while it was opened", path)
	}
	if err := chmodOpened(file, path, mode|ownerWrite); err != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdout_file %s: cannot set its permissions: %s", path, err)
	}
	return nil
}

func sameOpenFile(a, b *os.File) bool {
	aInfo, aErr := a.Stat()
	bInfo, bErr := b.Stat()
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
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

// openInputFile opens a stdin source. It is opened non-blocking, so a FIFO with no writer cannot
// block the open before the child starts, where neither the timeout nor cancellation applies.
// The descriptor is then checked and handed to the child in blocking mode. A missing file or a
// directory is refused, and where FIFOs exist, anything but a regular file.
func openInputFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|nonBlockFlag, 0)
	if err != nil {
		return nil, serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdin_file %s cannot be opened: %s", path, err)
	}
	if err := prepareInputDescriptor(file, path); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// acceptedInputMode reports whether a stdin_file can be read without waiting for another process:
// a regular file, or a character device such as /dev/null. FIFOs and sockets are refused, because
// reading them can wait indefinitely for a writer and bypass the call's timeout.
func acceptedInputMode(mode os.FileMode) bool {
	return mode.IsRegular() || mode&os.ModeCharDevice != 0
}

// prepareInputDescriptor checks the opened stdin source and restores blocking reads.
func prepareInputDescriptor(file *os.File, path string) error {
	info, err := file.Stat()
	switch {
	case err != nil:
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdin_file %s cannot be inspected: %s", path, err)
	case info.IsDir():
		return serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdin_file %s is a directory", path)
	case requireRegularInput && !acceptedInputMode(info.Mode()):
		return serviceFailure(errUtils.ErrProcessFileInvalid, nil, "stdin_file %s is not a regular file or character device", path)
	}
	if err := setBlocking(file); err != nil {
		return serviceFailure(errUtils.ErrProcessFileInvalid, err, "stdin_file %s cannot be prepared: %s", path, err)
	}
	return nil
}
