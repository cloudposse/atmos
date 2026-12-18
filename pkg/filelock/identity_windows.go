//go:build windows

package filelock

import (
	"os"
	"syscall"
)

// plannedIdentity returns the volume serial number and file index of the file path names. The
// file is opened only to read them.
func plannedIdentity(path string) (lockFileID, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return lockFileID{}, nil, err
	}
	defer file.Close()
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &info); err != nil {
		return lockFileID{}, nil, &os.PathError{Op: "GetFileInformationByHandle", Path: path, Err: err}
	}
	stat, err := file.Stat()
	return lockFileID{
		volume: uint64(info.VolumeSerialNumber),
		index:  uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
	}, stat, err
}
