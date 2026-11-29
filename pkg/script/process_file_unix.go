//go:build unix

package script

import "syscall"

// noFollowFlag makes opening a stdout_file fail when its last element is a symbolic link.
const noFollowFlag = syscall.O_NOFOLLOW
