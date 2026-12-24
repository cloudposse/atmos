//go:build windows

package toolchain

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// linkExposureBinary creates a hard link relative to the open cache directory.
// FileLinkInformation takes the source handle and destination parent handle;
// neither path can be redirected between verification and link creation.
func linkExposureBinary(source, directory *os.File, name string) error {
	path, err := windows.UTF16PtrFromString(source.Name())
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(path, windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	linkSource := os.NewFile(uintptr(handle), source.Name())
	defer linkSource.Close()
	if !sameOpenBinary(source, linkSource) {
		return ErrFileOperation
	}

	// The original (non-replacing) FileLinkInformation class is 11, also
	// used by Go's internal/syscall/windows.Linkat. Class 72 is the Ex form.
	const fileLinkInformation = 11
	info := struct {
		replaceIfExists byte
		rootDirectory   windows.Handle
		fileNameLength  uint32
		fileName        [windows.MAX_PATH]uint16
	}{rootDirectory: windows.Handle(directory.Fd())}
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	if len(encoded) > len(info.fileName) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	copy(info.fileName[:], encoded)
	info.fileNameLength = uint32(len(encoded)-1) * 2
	var status windows.IO_STATUS_BLOCK
	err = windows.NtSetInformationFile(handle, &status, &info.replaceIfExists, uint32(unsafe.Sizeof(info)), fileLinkInformation)
	var ntStatus windows.NTStatus
	if errors.As(err, &ntStatus) {
		return ntStatus.Errno()
	}
	return err
}
