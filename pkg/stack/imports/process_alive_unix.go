//go:build !windows

package imports

import (
	"errors"
	"syscall"
)

// processAlive reports whether a process with the ID pid is running. A process owned by another user
// counts as running.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
