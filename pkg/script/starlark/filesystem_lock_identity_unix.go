//go:build unix

package starlark

import (
	"fmt"
	"os"
	"syscall"
)

// lockFileIdentity returns the device and inode of the file path names, following symlinks.
func lockFileIdentity(path string) (lockFileID, error) {
	info, err := os.Stat(path)
	if err != nil {
		return lockFileID{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return lockFileID{}, fmt.Errorf("%w: no device and inode for %s", os.ErrInvalid, path)
	}
	return lockFileID{volume: statFieldUint64(stat.Dev), index: statFieldUint64(stat.Ino)}, nil
}

// statFieldUint64 widens a Stat_t field whose integer type varies by platform (Dev is int32 on
// Darwin and uint64 on Linux). Only equality and a stable order matter, so the sign reinterpretation
// of a negative device number is harmless; the type parameter keeps the conversion valid everywhere.
func statFieldUint64[T ~int32 | ~int64 | ~uint32 | ~uint64](v T) uint64 {
	return uint64(v)
}
