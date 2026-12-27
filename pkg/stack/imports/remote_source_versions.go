package imports

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/filelock"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// A cached source repo lives in its own directory, <base>/<name>.clones/, which holds one directory per
// refresh (a version), a pointer file naming the version to reuse across runs, and the leases of the runs
// that use a version:
//
//	<name>.clones/
//	  lock                           held briefly while a version is taken, published or removed
//	  current                        the name of the newest published version
//	  v-<unixnano>-<rand>/           one clone with its ready marker
//	  leases/v-<unixnano>-<rand>/lease-<rand>  a run that uses that version
//
// A version is cloned into a new directory, completed (credentials removed, ready marker written) and only
// then published by replacing the pointer file with a rename. A published version is never changed. A run
// takes a lease on each version it uses, under the lock, and keeps it until the run ends. Cleanup, also
// under the lock, removes only versions that are not current and have no lease of a running process, so
// a version is never removed while a run uses it, however long that run takes.
const (
	// SourceClonesDirSuffix names the per-source directory that holds the versions.
	sourceClonesDirSuffix = ".clones"
	// LegacySourceDirSuffix names the single clone directory used by earlier Atmos versions.
	legacySourceDirSuffix = ".source"
	// SourceVersionPrefix starts the name of every version directory, complete or not.
	sourceVersionPrefix = "v-"
	// SourcePointerName is the pointer file naming the current version.
	sourcePointerName = "current"
	// SourcePointerTempPrefix starts the name of a pointer file that is being written.
	sourcePointerTempPrefix = "current-"
	// SourceLockName is the lock file of the per-source directory. It is never removed.
	sourceLockName = "lock"
	// SourceLeasesDirName is the directory that holds the leases of each version.
	sourceLeasesDirName = "leases"
	// SourceTrashPrefix starts the name of a version that is being removed.
	sourceTrashPrefix = "trash-"
	// SourceClonesDirPerm is the mode of the per-source directory.
	sourceClonesDirPerm = 0o700
	// SourcePointerRenameAttempts and sourcePointerRenameDelay bound the retries of the pointer rename,
	// which can fail on Windows while another program, such as a virus scanner, has the file open.
	sourcePointerRenameAttempts = 5
	sourcePointerRenameDelay    = 20 * time.Millisecond
)

// sourceLockTimeout bounds the wait for the lock of a per-source directory. The lock is held only for
// short file operations, never during a clone. Tests shorten it.
var sourceLockTimeout = time.Minute

// sourceVersions is the versioned cache of one source repo.
type sourceVersions struct {
	// dir is the per-source directory, <base>/<name>.clones.
	dir string
}

// newSourceVersions returns the versioned cache of the source repo identified by uri (without credentials).
func newSourceVersions(baseDir, uri string) sourceVersions {
	return sourceVersions{dir: sourceClonesDir(baseDir, uri)}
}

// sourceClonesDir returns the per-source directory of the source repo identified by uri.
func sourceClonesDir(baseDir, uri string) string {
	return filepath.Join(baseDir, uriToTempName(uri)+sourceClonesDirSuffix)
}

// legacySourceDir returns the single clone directory that earlier Atmos versions used for uri.
func legacySourceDir(baseDir, uri string) string {
	return filepath.Join(baseDir, uriToTempName(uri)+legacySourceDirSuffix)
}

// pointerPath returns the path of the pointer file.
func (v sourceVersions) pointerPath() string {
	return filepath.Join(v.dir, sourcePointerName)
}

// withLock runs fn while holding the lock of the per-source directory, which it creates when needed.
func (v sourceVersions) withLock(fn func() error) error {
	if err := os.MkdirAll(v.dir, sourceClonesDirPerm); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sourceLockTimeout)
	defer cancel()
	return filelock.New(filepath.Join(v.dir, sourceLockName)).WithExclusive(ctx, fn)
}

// newVersion creates an empty, unpublished version directory to clone into, with a lease of this run.
func (v sourceVersions) newVersion() (dir, lease string, err error) {
	err = v.withLock(func() error {
		created, err := os.MkdirTemp(v.dir, fmt.Sprintf("%s%d-", sourceVersionPrefix, time.Now().UnixNano()))
		if err != nil {
			return err
		}
		taken, err := v.addLease(filepath.Base(created))
		if err != nil {
			_ = os.RemoveAll(created)
			return err
		}
		dir, lease = created, taken
		return nil
	})
	return dir, lease, err
}

// currentName returns the name of the version the pointer file names, if it names a valid version.
func (v sourceVersions) currentName() (string, bool) {
	data, err := os.ReadFile(v.pointerPath())
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(data))
	if !strings.HasPrefix(name, sourceVersionPrefix) || filepath.Base(name) != name {
		return "", false
	}
	return name, true
}

// acquireCurrent returns the current version with a lease of this run when ttl is set and the version is
// still fresh. It returns an empty dir when there is no such version.
func (v sourceVersions) acquireCurrent(ttl string) (dir, lease string, err error) {
	if ttl == "" {
		return "", "", nil
	}
	err = v.withLock(func() error {
		name, ok := v.currentName()
		if !ok {
			return nil
		}
		if !sourceCacheFresh(filepath.Join(v.dir, name), ttl) {
			return nil
		}
		var err error
		dir, lease, err = v.leaseVersion(name)
		return err
	})
	return dir, lease, err
}

// leaseVersion takes a lease of this run on the version called name. It returns an empty dir when the
// version is gone once the lease is taken: a process that does not share the file locks of this one may have
// removed it just before. See retireVersion for the other half of this check. The caller holds the lock.
func (v sourceVersions) leaseVersion(name string) (dir, lease string, err error) {
	taken, err := v.addLease(name)
	if err != nil {
		return "", "", err
	}
	version := filepath.Join(v.dir, name)
	if !sourceVersionComplete(version) {
		releaseSourceLease(taken)
		return "", "", nil
	}
	return version, taken, nil
}

// sourceVersionComplete reports whether the version at dir exists and is complete: its ready marker is
// written last, after the credentials are removed from the clone.
func sourceVersionComplete(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, sourceReadyFileName))
	return err == nil
}

// publishAndCleanup makes the complete version at versionDir the current one and removes, best effort,
// the versions no running process uses. When the pointer cannot be replaced, the version stays unpublished
// and is used by this run only. It fails, and leaves the pointer as it is, when the version was removed
// before it could be published, so the pointer never names a version that is gone.
func (v sourceVersions) publishAndCleanup(versionDir string) error {
	err := v.withLock(func() error {
		if !sourceVersionComplete(versionDir) {
			return sourceVersionRemovedError(versionDir)
		}
		err := v.publish(versionDir)
		if errors.Is(err, errUtils.ErrInvalidRemoteImport) {
			return err
		}
		if err != nil {
			log.Debug("Could not publish the cached remote import clone; this run uses it alone",
				"dir", versionDir, "error", err)
		}
		v.retireUnused()
		return nil
	})
	if errors.Is(err, errUtils.ErrInvalidRemoteImport) {
		return err
	}
	if err != nil {
		log.Debug("Could not clean up the cached remote import clones", "dir", v.dir, "error", err)
	}
	v.emptyTrash()
	return nil
}

// clear removes the pointer file and every version no other run uses. Versions that are still leased stay,
// with their leases, for the runs that read them; a later refresh removes them. Clones that a run left
// incomplete when it ended are removed right away.
func (v sourceVersions) clear() error {
	err := v.withLock(func() error {
		if err := os.Remove(v.pointerPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		v.removeAbandonedStages()
		v.retireUnused()
		return nil
	})
	v.emptyTrash()
	return err
}

// clearSourceVersions clears the versioned cache of every source under baseDir.
func clearSourceVersions(baseDir string) error {
	entries, err := os.ReadDir(baseDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if entry.IsDir() && isSourceClonesDir(entry.Name()) {
			errs = append(errs, sourceVersions{dir: filepath.Join(baseDir, entry.Name())}.clear())
		}
	}
	return errors.Join(errs...)
}

// isSourceClonesDir reports whether name is the name of a per-source directory.
func isSourceClonesDir(name string) bool {
	return strings.HasSuffix(name, sourceClonesDirSuffix)
}

// sourceVersionRemovedError reports that the version at dir was removed before this run could use it.
func sourceVersionRemovedError(dir string) error {
	return errUtils.Build(errUtils.ErrInvalidRemoteImport).
		WithCause(fs.ErrNotExist).
		WithExplanation("The cached clone of the remote import was removed before this run could use it").
		WithHint("Run the command again to fetch the remote import again").
		WithContext("dir", dir).
		Err()
}

// publish makes the version at versionDir the current one. When the version turns out to be gone, because a
// process that does not share the file locks of this one removed it, the pointer is set to the newest
// complete version instead and publish fails. The caller holds the lock.
func (v sourceVersions) publish(versionDir string) error {
	if err := v.writePointer(filepath.Base(versionDir)); err != nil {
		return err
	}
	if sourceVersionComplete(versionDir) {
		return nil
	}
	removedErr := sourceVersionRemovedError(versionDir)
	if newest := v.newestComplete(); newest != "" {
		return errors.Join(removedErr, v.writePointer(newest))
	}
	return errors.Join(removedErr, os.Remove(v.pointerPath()))
}

// newestComplete returns the name of the newest complete version, or an empty string when there is none.
// Version names start with their creation time, so they sort by age.
func (v sourceVersions) newestComplete() string {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return ""
	}
	for i := len(entries) - 1; i >= 0; i-- {
		name := entries[i].Name()
		if strings.HasPrefix(name, sourceVersionPrefix) && sourceVersionComplete(filepath.Join(v.dir, name)) {
			return name
		}
	}
	return ""
}

// writePointer writes name to a temp file and renames it over the pointer file. The caller holds the lock.
func (v sourceVersions) writePointer(name string) error {
	tmp, err := os.CreateTemp(v.dir, sourcePointerTempPrefix+"*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.WriteString(name)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameWithRetry(tmpName, v.pointerPath()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// renameWithRetry renames from to to, retrying briefly when the rename fails.
func renameWithRetry(from, to string) error {
	err := os.Rename(from, to)
	for attempt := 1; err != nil && attempt < sourcePointerRenameAttempts; attempt++ {
		time.Sleep(sourcePointerRenameDelay)
		err = os.Rename(from, to)
	}
	return err
}

// retireUnused moves every version that is not current and has no lease of a running process to a trash
// name, removes the leases of finished runs and the pointer temp files of interrupted publishes. The
// caller holds the lock, so no run can take a lease on a version while it is retired. Nothing with another
// name is touched.
func (v sourceVersions) retireUnused() {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return
	}
	current, _ := v.currentName()
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, sourcePointerTempPrefix):
			// Pointer temp files are renamed under the lock, so one that is left was abandoned.
			_ = os.Remove(filepath.Join(v.dir, name))
		case strings.HasPrefix(name, sourceVersionPrefix):
			if v.hasLiveLease(name) || name == current {
				continue
			}
			v.retireVersion(name)
		}
	}
	v.removeOrphanLeases()
}

// retireVersion moves the version called name to a trash name and removes its leases. A process that does
// not share the file locks of this one may take a lease after the caller checked for one, so the leases are
// checked again after the move, and a version that is leased by then is moved back. The caller holds the lock.
func (v sourceVersions) retireVersion(name string) {
	version, trash := filepath.Join(v.dir, name), filepath.Join(v.dir, sourceTrashPrefix+name)
	if os.Rename(version, trash) != nil {
		return
	}
	if v.hasLiveLease(name) {
		_ = os.Rename(trash, version)
		return
	}
	_ = os.RemoveAll(v.leaseDir(name))
}

// removeAbandonedStages removes the incomplete versions whose run has ended, also when that run refreshed its
// lease a short time ago. Such a clone may still have the credentials of its fetch URL. The caller holds the
// lock.
func (v sourceVersions) removeAbandonedStages() {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		version := filepath.Join(v.dir, name)
		if !strings.HasPrefix(name, sourceVersionPrefix) || sourceVersionComplete(version) || v.hasLockedLease(name) {
			continue
		}
		if os.Rename(version, filepath.Join(v.dir, sourceTrashPrefix+name)) == nil {
			_ = os.RemoveAll(v.leaseDir(name))
		}
	}
}

// emptyTrash removes, best effort, the versions retired by retireUnused. It runs without the lock: a
// retired version has no lease and no run can take one.
func (v sourceVersions) emptyTrash() {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), sourceTrashPrefix) {
			_ = os.RemoveAll(filepath.Join(v.dir, entry.Name()))
		}
	}
}

// fetchSourceVersion clones the source into a new version with a lease of this run, completes and
// publishes it, and removes unused versions and the legacy clone directory named with credentials.
func (r *RemoteImporter) fetchSourceVersion(src cachedSource, versions sourceVersions) (dir, lease string, err error) {
	dir, lease, err = versions.newVersion()
	if err != nil {
		return "", "", err
	}
	if err := r.populateSourceVersion(src, dir); err != nil {
		_ = os.RemoveAll(dir)
		releaseSourceLease(lease)
		return "", "", err
	}
	if err := versions.publishAndCleanup(dir); err != nil {
		releaseSourceLease(lease)
		return "", "", err
	}
	removeCredentialLegacySourceDir(r.cache.BaseDir(), src)
	return dir, lease, nil
}

// populateSourceVersion clones the source into dir, removes credentials from the clone's remote URLs and
// writes the ready marker.
//
// Each fetch clones into a new version, and the downloader sets the remote from the URL it is given, so a
// cached clone's own remote is never fetched from again and needs no credentials.
func (r *RemoteImporter) populateSourceVersion(src cachedSource, dir string) error {
	if err := r.downloader.Fetch(src.fetchURI, dir, downloader.ClientModeDir, defaultDownloadTimeout); err != nil {
		return err
	}
	if err := downloader.StripCloneRemoteCredentials(dir); err != nil {
		return err
	}
	return writeSourceMetadata(dir, src.cacheURI)
}

// removeCredentialLegacySourceDir removes, best effort, the single clone directory that earlier Atmos versions
// cached for this source under a name made from a fetch URL with credentials. That clone can keep the
// credentials in its ready marker and remote URL, so it is removed even though an older Atmos run may
// still read it. The directory named from the URL without credentials holds none and is left for older
// Atmos versions that may still run.
func removeCredentialLegacySourceDir(baseDir string, src cachedSource) {
	if src.fetchURI != src.cacheURI {
		_ = os.RemoveAll(legacySourceDir(baseDir, src.fetchURI))
	}
}
