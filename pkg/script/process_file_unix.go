//go:build unix

package script

import (
	"os"
	"syscall"
)

// noFollowFlag makes opening a stdout_file fail when its last element is a symbolic link.
const noFollowFlag = syscall.O_NOFOLLOW

// nonBlockFlag keeps opening a FIFO named by stdin_file, or swapped in for stdout_file, from
// blocking; it has no effect on the regular files that are accepted.
const nonBlockFlag = syscall.O_NONBLOCK

// requireRegularInput refuses a stdin_file that is a FIFO, socket, or device: reading one can
// block without end, outside the command's timeout.
const requireRegularInput = true

// chmodOpened sets the permissions of the file through its descriptor, so a path swapped for a
// symbolic link after the file was opened cannot redirect the change to another file.
func chmodOpened(file *os.File, _ string, mode os.FileMode) error {
	return file.Chmod(mode)
}

// setBlocking clears O_NONBLOCK, which the open set and the child would otherwise inherit with
// the shared open file description.
func setBlocking(file *os.File) error {
	raw, err := file.SyscallConn()
	if err != nil {
		return err
	}
	var setErr error
	if err := raw.Control(func(fd uintptr) { setErr = syscall.SetNonblock(int(fd), false) }); err != nil {
		return err
	}
	return setErr
}
