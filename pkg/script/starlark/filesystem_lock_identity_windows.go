//go:build windows

package starlark

import (
	"os"
	"syscall"
)

// lockFileIdentity returns the volume serial number and file index of the file path names. The
// file is opened only to read them.
func lockFileIdentity(path string) (lockFileID, error) {
	file, err := os.Open(path)
	if err != nil {
		return lockFileID{}, err
	}
	defer file.Close()
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &info); err != nil {
		return lockFileID{}, &os.PathError{Op: "GetFileInformationByHandle", Path: path, Err: err}
	}
	return lockFileID{
		volume: uint64(info.VolumeSerialNumber),
		index:  uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
	}, nil
}
