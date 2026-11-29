//go:build unix

package script

import "syscall"

// noFollowFlag makes opening a stdout_file fail when its last element is a symbolic link.
const noFollowFlag = syscall.O_NOFOLLOW

// nonBlockFlag keeps opening a FIFO swapped in for stdout_file from blocking; it has no effect
// on the regular files that are accepted.
const nonBlockFlag = syscall.O_NONBLOCK
