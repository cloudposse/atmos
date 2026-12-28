package imports

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cloudposse/atmos/pkg/filelock"
)

// A lease is an empty file, leases/<version>/lease-<rand>, that marks a version as used by a running
// process. A lease counts as held while either of these is true:
//
//   - The process holds the OS file lock on the lease file. The OS keeps that lock until the process ends,
//     also while the process is suspended, so a run that resumes later still finds its version.
//   - The process refreshed the modification time of the lease file within sourceLeaseLifetime, which it
//     does every sourceLeaseRefreshInterval. This covers a cache shared with a container or another host
//     where file locks are not shared.
//
// On one host, a version therefore stays protected for the whole run, however long it takes and also while the
// run is suspended. Where file locks are not shared, it stays protected unless the run is suspended for longer
// than sourceLeaseLifetime. No process ID is involved.

// sourceLeaseRefreshInterval is how often a process refreshes its leases. Tests shorten it.
var sourceLeaseRefreshInterval = time.Minute

// sourceLeaseLifetime is how long after its last refresh a lease counts as held. It is many refresh
// intervals long, so a busy machine or a small clock difference between hosts does not expire a lease.
const sourceLeaseLifetime = 10 * time.Minute

// sourceLeasePrefix starts the name of every lease file.
const sourceLeasePrefix = "lease-"

// sourceReplacedLeaseName is the lease file that addReplacedLease leaves on a version.
const sourceReplacedLeaseName = sourceLeasePrefix + "replaced"

// sourceLeaseKeeper keeps the leases this process holds.
var sourceLeaseKeeper = &leaseKeeper{leases: make(map[string]func())}

// leaseKeeper holds the file locks of the lease files of this process, and refreshes their modification
// time, until they are released.
type leaseKeeper struct {
	mu sync.Mutex
	// leases maps the path of each lease file to the function that releases its file lock.
	leases  map[string]func()
	started bool
}

// add starts refreshing the lease file at path, whose file lock unlock releases, and starts the refresh
// loop on first use.
func (k *leaseKeeper) add(path string, unlock func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.leases[path] = unlock
	if !k.started {
		k.started = true
		go k.run(sourceLeaseRefreshInterval)
	}
}

// remove stops refreshing the lease file at path and releases its file lock.
func (k *leaseKeeper) remove(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if unlock, ok := k.leases[path]; ok {
		unlock()
		delete(k.leases, path)
	}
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

// addLease records a lease of this process on version, locks its file, starts refreshing it and returns
// its path. The caller holds the lock of the per-source directory.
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
	ctx, cancel := context.WithTimeout(context.Background(), sourceLockTimeout)
	defer cancel()
	unlock, err := filelock.New(file.Name()).Exclusive(ctx)
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	sourceLeaseKeeper.add(file.Name(), unlock)
	return file.Name(), nil
}

// addReplacedLease records a lease on version, which is about to stop being current, that no process locks or
// refreshes. It keeps the version for sourceLeaseLifetime more, so a run that read the pointer file just before
// can still take its own lease, also where the lock is not shared. The caller holds the lock.
func (v sourceVersions) addReplacedLease(version string) error {
	dir := v.leaseDir(version)
	if err := os.MkdirAll(dir, sourceClonesDirPerm); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, sourceReplacedLeaseName), nil, sourceReadyFilePerm)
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
		path := filepath.Join(dir, entry.Name())
		if leaseRefreshed(entry) || leaseLocked(path) {
			live = true
			continue
		}
		_ = os.Remove(path)
	}
	return live
}

// hasLockedLease reports whether a process, running or suspended, holds the file lock of a lease on version.
// Leases that cannot be read count as locked. The caller holds the lock of the per-source directory.
func (v sourceVersions) hasLockedLease(version string) bool {
	dir := v.leaseDir(version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, entry := range entries {
		if leaseLocked(filepath.Join(dir, entry.Name())) {
			return true
		}
	}
	return false
}

// leaseRefreshed reports whether the lease file entry was refreshed within sourceLeaseLifetime. A lease
// whose time cannot be read counts as refreshed.
func leaseRefreshed(entry os.DirEntry) bool {
	info, err := entry.Info()
	if err != nil {
		return true
	}
	return time.Since(info.ModTime()) < sourceLeaseLifetime
}

// leaseLocked reports whether a process, running or suspended, holds the file lock of the lease file at
// path. A lease whose lock cannot be checked counts as locked.
func leaseLocked(path string) bool {
	unlock, acquired, err := filelock.New(path).TryExclusive()
	if err != nil || !acquired {
		return true
	}
	unlock()
	return false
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

// releaseSourceLease stops refreshing the lease file at path, releases its lock and removes it, best effort.
func releaseSourceLease(path string) {
	if path != "" {
		sourceLeaseKeeper.remove(path)
		_ = os.Remove(path)
	}
}
