package imports

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A lease is an empty file, leases/<version>/lease-<rand>, that marks a version as used by a running
// process. The process refreshes the modification time of its leases every sourceLeaseRefreshInterval for
// as long as it runs, and a lease counts as held while it was refreshed within sourceLeaseLifetime. A
// version therefore stays protected for the whole run, however long it takes, and its lease expires a few
// minutes after the process stops. This needs no process ID, so it works the same when the cache is shared
// with another PID namespace or host, such as a container that mounts the host's cache. A lease holds no
// open file, so it never keeps the cache directory from being removed.

// sourceLeaseRefreshInterval is how often a process refreshes its leases. Tests shorten it.
var sourceLeaseRefreshInterval = time.Minute

// sourceLeaseLifetime is how long after its last refresh a lease counts as held. It is many refresh
// intervals long, so a busy machine or a small clock difference between hosts does not expire a lease.
const sourceLeaseLifetime = 10 * time.Minute

// sourceLeasePrefix starts the name of every lease file.
const sourceLeasePrefix = "lease-"

// sourceLeaseKeeper refreshes the leases this process holds.
var sourceLeaseKeeper = &leaseKeeper{leases: make(map[string]struct{})}

// leaseKeeper refreshes the modification time of the lease files of this process until they are released.
type leaseKeeper struct {
	mu      sync.Mutex
	leases  map[string]struct{}
	started bool
}

// add starts refreshing the lease file at path, and starts the refresh loop on first use.
func (k *leaseKeeper) add(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.leases[path] = struct{}{}
	if !k.started {
		k.started = true
		go k.run(sourceLeaseRefreshInterval)
	}
}

// remove stops refreshing the lease file at path.
func (k *leaseKeeper) remove(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.leases, path)
}

// run refreshes the leases every interval for the life of the process.
func (k *leaseKeeper) run(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		k.refresh()
	}
}

// refresh sets the modification time of every lease file of this process to now, best effort.
func (k *leaseKeeper) refresh() {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	for path := range k.leases {
		_ = os.Chtimes(path, now, now)
	}
}

// leaseDir returns the directory that holds the leases of version.
func (v sourceVersions) leaseDir(version string) string {
	return filepath.Join(v.dir, sourceLeasesDirName, version)
}

// addLease records a lease of this process on version, starts refreshing it and returns its path. The
// caller holds the lock.
func (v sourceVersions) addLease(version string) (string, error) {
	dir := v.leaseDir(version)
	if err := os.MkdirAll(dir, sourceClonesDirPerm); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, sourceLeasePrefix+"*")
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	sourceLeaseKeeper.add(file.Name())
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

// leaseHeld reports whether the lease file entry was refreshed within sourceLeaseLifetime. A lease whose
// time cannot be read counts as held.
func leaseHeld(entry os.DirEntry) bool {
	info, err := entry.Info()
	if err != nil {
		return true
	}
	return time.Since(info.ModTime()) < sourceLeaseLifetime
}

// removeOrphanLeases removes, best effort, the leases of versions that no longer exist and the expired
// leases of the versions that do. The caller holds the lock.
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

// releaseSourceLease stops refreshing the lease file at path and removes it, best effort.
func releaseSourceLease(path string) {
	if path != "" {
		sourceLeaseKeeper.remove(path)
		_ = os.Remove(path)
	}
}
