//go:build windows

package filesystem

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const ownerWritePermission os.FileMode = 0o200

// replaceWindowsFile replaces a completed sibling file. Both names are basenames.
func replaceWindowsFile(root *os.Root, source, target string) error {
	err := root.Rename(source, target)
	if err == nil {
		return nil
	}
	info, statErr := root.Lstat(target)
	if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&ownerWritePermission != 0 {
		return err
	}
	if retryErr := renameOverReadOnly(root, source, target); retryErr != nil {
		return errors.Join(err, retryErr)
	}
	return nil
}

// Go's Root.Rename uses POSIX replacement but omits IGNORE_READONLY_ATTRIBUTE.
// Ask the filesystem to replace the name without changing attributes on the old
// file, including any hard links or handles that continue to refer to it.
func renameOverReadOnly(root *os.Root, source, target string) error {
	parent, err := root.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	name, err := windows.NewNTUnicodeString(source)
	if err != nil {
		return err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.SYNCHRONIZE, &attrs, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	// FILE_RENAME_INFORMATION_EX uses a byte count for the UTF-16 basename.
	const fileRenameInformationEx = 65
	info := struct {
		flags         uint32
		rootDirectory windows.Handle
		nameBytes     uint32
		name          [windows.MAX_PATH]uint16
	}{
		flags:         windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS | windows.FILE_RENAME_IGNORE_READONLY_ATTRIBUTE,
		rootDirectory: attrs.RootDirectory,
	}
	newName, err := windows.NewNTUnicodeString(target)
	if err != nil {
		return err
	}
	encoded := newName.Slice()
	if len(encoded) > len(info.name) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	copy(info.name[:], encoded)
	info.nameBytes = uint32(newName.Length)
	return windows.NtSetInformationFile(handle, &status, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), fileRenameInformationEx)
}
