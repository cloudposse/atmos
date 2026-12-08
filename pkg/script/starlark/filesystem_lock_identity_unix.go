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
	//nolint:unconvert,gosec // Dev is signed on some platforms; only equality and a stable order matter.
	return lockFileID{volume: uint64(stat.Dev), index: uint64(stat.Ino)}, nil
}
