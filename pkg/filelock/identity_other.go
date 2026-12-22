//go:build !unix && !windows

package filelock

import "os"

// plannedIdentity falls back to the canonical path where the platform exposes no file
// identity: locks are then ordered and deduplicated by path name, and hard links are not merged.
func plannedIdentity(path string) (lockFileID, os.FileInfo, error) {
	info, err := os.Stat(path)
	return lockFileID{path: path}, info, err
}
