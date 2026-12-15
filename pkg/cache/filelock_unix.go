//go:build !windows

package cache

import "github.com/cloudposse/atmos/pkg/perf"

// NewFileLock preserves the cache package API while using a stable sibling
// lock file that survives atomic cache-file replacement.
func NewFileLock(path string) FileLock {
	defer perf.Track(nil, "cache.NewFileLock")()

	return NewFileLockAtPath(path + ".lock")
}

// NewFileLockAtPath creates a FileLock that uses lockPath directly. Use this
// when compatibility requires a lock name other than targetPath + ".lock".
func NewFileLockAtPath(lockPath string) FileLock {
	defer perf.Track(nil, "cache.NewFileLockAtPath")()

	return &flockFileLock{lockPath: lockPath}
}
