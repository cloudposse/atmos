//go:build unix

package script

import (
	"os"
	"syscall"
)

// noFollowFlag makes opening a stdout_file fail when its last element is a symbolic link.
const noFollowFlag = syscall.O_NOFOLLOW

// nonBlockFlag keeps opening a FIFO swapped in for stdout_file from blocking; it has no effect
// on the regular files that are accepted.
const nonBlockFlag = syscall.O_NONBLOCK

// chmodOpened sets the permissions of the file through its descriptor, so a path swapped for a
// symbolic link after the file was opened cannot redirect the change to another file.
func chmodOpened(file *os.File, _ string, mode os.FileMode) error {
	return file.Chmod(mode)
}
