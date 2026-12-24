package imports

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A lease is an empty file, leases/<version>/<pid>-<rand>, that marks a version as used by the process with
// that ID. A lease stays for the whole run; once the process has exited, a later cleanup removes it. A
// lease holds no open file, so it never keeps the cache directory from being removed. The cache is local
// to the machine, so a process ID identifies the holder; if the ID is reused by another process, the
// version is only kept longer.

// sourceLeaseHolderAlive reports whether the process with the ID pid is running. Tests replace it.
var sourceLeaseHolderAlive = func(pid int) bool {
	return pid == os.Getpid() || processAlive(pid)
}

// leaseDir returns the directory that holds the leases of version.
func (v sourceVersions) leaseDir(version string) string {
	return filepath.Join(v.dir, sourceLeasesDirName, version)
}

// addLease records a lease of this process on version and returns its path. The caller holds the lock.
func (v sourceVersions) addLease(version string) (string, error) {
	dir := v.leaseDir(version)
	if err := os.MkdirAll(dir, sourceClonesDirPerm); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, fmt.Sprintf("%d-*", os.Getpid()))
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// hasLiveLease reports whether a running process holds a lease on version, and removes the leases of
// processes that have exited. Leases that cannot be read count as held. The caller holds the lock.
func (v sourceVersions) hasLiveLease(version string) bool {
	dir := v.leaseDir(version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	live := false
	for _, entry := range entries {
		pid, ok := leaseHolderPID(entry.Name())
		if ok && sourceLeaseHolderAlive(pid) {
			live = true
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
	return live
}

// removeOrphanLeases removes, best effort, the leases of versions that no longer exist and prunes the
// leases of exited processes on the versions that do. The caller holds the lock.
func (v sourceVersions) removeOrphanLeases() {
	root := filepath.Join(v.dir, sourceLeasesDirName)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if _, err := os.Stat(filepath.Join(v.dir, name)); os.IsNotExist(err) {
			_ = os.RemoveAll(filepath.Join(root, name))
			continue
		}
		v.hasLiveLease(name)
	}
}

// leaseHolderPID returns the process ID at the start of a lease file name.
func leaseHolderPID(name string) (int, bool) {
	prefix, _, found := strings.Cut(name, "-")
	if !found {
		return 0, false
	}
	pid, err := strconv.Atoi(prefix)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// releaseSourceLease removes, best effort, the lease file at path.
func releaseSourceLease(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
