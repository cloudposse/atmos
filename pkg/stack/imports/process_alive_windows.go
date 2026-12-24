//go:build windows

package imports

import (
	"errors"

	"golang.org/x/sys/windows"
)

// processAlive reports whether a process with the ID pid is running. A process that cannot be opened for
// another reason, such as access, counts as running.
func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	// An exited process can stay open while other handles to it exist; its signal state tells.
	event, err := windows.WaitForSingleObject(handle, 0)
	return err != nil || event != windows.WAIT_OBJECT_0
}
