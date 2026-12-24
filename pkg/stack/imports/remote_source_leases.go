package imports

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A lease is an empty file, leases/<version>/<namespace>-<pid>-<rand>, that marks a version as used by the
// process with that ID. A lease stays for the whole run; once the process has exited, a later cleanup
// removes it. A lease holds no open file, so it never keeps the cache directory from being removed.
//
// A process ID means something only in the PID namespace it comes from, and the cache can be shared with
// another one, for example a container that mounts the host's cache. The namespace part of the name tells
// them apart: a lease of the same namespace is checked against the running processes; a lease of another
// namespace cannot be checked, so it counts as held for foreignLeaseLifetime after it was written. If a
// process ID is reused by another process, the version is only kept longer.

// foreignLeaseLifetime is how long a lease written in another PID namespace or on another host counts as
// held. It is far longer than any run.
const foreignLeaseLifetime = 24 * time.Hour

// sourceLeaseHolderAlive reports whether the process with the ID pid, in this PID namespace, is running.
// Tests replace it.
var sourceLeaseHolderAlive = func(pid int) bool {
	return pid == os.Getpid() || processAlive(pid)
}

// sourceLeaseNamespace identifies the host and PID namespace of this process in lease names.
var sourceLeaseNamespace = sync.OnceValue(func() string {
	host, _ := os.Hostname()
	// On Linux this names the PID namespace, such as "pid:[4026531836]"; elsewhere it is empty.
	pidNamespace, _ := os.Readlink("/proc/self/ns/pid")
	sum := sha256.Sum256([]byte(runtime.GOOS + "\x00" + host + "\x00" + pidNamespace))
	return hex.EncodeToString(sum[:6])
})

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
	file, err := os.CreateTemp(dir, fmt.Sprintf("%s-%d-*", sourceLeaseNamespace(), os.Getpid()))
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// hasLiveLease reports whether a lease on version is held, and removes the leases that are not. Leases that
// cannot be read count as held. The caller holds the lock.
func (v sourceVersions) hasLiveLease(version string) bool {
	dir := v.leaseDir(version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	live := false
	for _, entry := range entries {
		if leaseHeld(entry) {
			live = true
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
	return live
}

// leaseHeld reports whether the lease file entry is still held: by a running process of this PID
// namespace, or, for another namespace, by a lease written less than foreignLeaseLifetime ago.
func leaseHeld(entry os.DirEntry) bool {
	namespace, pid, ok := parseLeaseName(entry.Name())
	if !ok {
		return false
	}
	if namespace == sourceLeaseNamespace() {
		return sourceLeaseHolderAlive(pid)
	}
	info, err := entry.Info()
	if err != nil {
		return true
	}
	return time.Since(info.ModTime()) < foreignLeaseLifetime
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

// parseLeaseName returns the namespace and the process ID at the start of a lease file name.
func parseLeaseName(name string) (namespace string, pid int, ok bool) {
	parts := strings.SplitN(name, "-", 3)
	if len(parts) != 3 || parts[0] == "" {
		return "", 0, false
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil || pid <= 0 {
		return "", 0, false
	}
	return parts[0], pid, true
}

// releaseSourceLease removes, best effort, the lease file at path.
func releaseSourceLease(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
