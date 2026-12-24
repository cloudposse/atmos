package imports

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudposse/atmos/pkg/downloader"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// A cached source repo lives in its own directory, <base>/<name>.clones/, which holds one directory per
// refresh (a version) and a pointer file naming the version to reuse across runs:
//
//	<name>.clones/
//	  current             the name of the newest published version
//	  v-<unixnano>-<rand>/ one complete clone with its ready marker
//
// A version is cloned into a new directory, completed (credentials removed, ready marker written) and only
// then published by replacing the pointer file with a rename. A published version is never changed, so a
// process can keep reading the version it resolved while another process publishes a newer one. Nothing
// needs a lock, which also keeps this working on Windows.
const (
	// sourceClonesDirSuffix names the per-source directory that holds the versions.
	sourceClonesDirSuffix = ".clones"
	// legacySourceDirSuffix names the single clone directory used by earlier Atmos versions.
	legacySourceDirSuffix = ".source"
	// sourceVersionPrefix starts the name of every version directory, complete or not.
	sourceVersionPrefix = "v-"
	// sourcePointerName is the pointer file naming the current version.
	sourcePointerName = "current"
	// sourcePointerTempPrefix starts the name of a pointer file that is being written.
	sourcePointerTempPrefix = "current-"
	// sourceClonesDirPerm is the mode of the per-source directory.
	sourceClonesDirPerm = 0o700
	// sourceVersionGracePeriod is how long a version that is no longer current is kept after its last use,
	// and how long an unfinished version or pointer file is kept. It is much longer than a clone takes
	// (see defaultDownloadTimeout) and than the time a run reads the files it resolved.
	sourceVersionGracePeriod = time.Hour
	// sourcePointerRenameAttempts and sourcePointerRenameDelay bound the retries of the pointer rename,
	// which can fail on Windows while another process has the pointer file open.
	sourcePointerRenameAttempts = 5
	sourcePointerRenameDelay    = 20 * time.Millisecond
)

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

// newVersionDir creates an empty, unpublished version directory to clone into.
func (v sourceVersions) newVersionDir() (string, error) {
	if err := os.MkdirAll(v.dir, sourceClonesDirPerm); err != nil {
		return "", err
	}
	return os.MkdirTemp(v.dir, fmt.Sprintf("%s%d-", sourceVersionPrefix, time.Now().UnixNano()))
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

// reuseCurrent returns the current version when ttl is set and the version is still fresh. The version is
// marked as in use before its ready marker is checked, so cleanup in another process keeps it.
func (v sourceVersions) reuseCurrent(ttl string) (string, bool) {
	if ttl == "" {
		return "", false
	}
	name, ok := v.currentName()
	if !ok {
		return "", false
	}
	dir := filepath.Join(v.dir, name)
	if markSourceVersionInUse(dir) != nil || !sourceCacheFresh(dir, ttl) {
		return "", false
	}
	return dir, true
}

// publish makes the complete version at versionDir the current one by writing the pointer to a temp file
// and renaming it over the pointer file.
func (v sourceVersions) publish(versionDir string) error {
	tmp, err := os.CreateTemp(v.dir, sourcePointerTempPrefix+"*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.WriteString(filepath.Base(versionDir))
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

// cleanup removes, best effort, versions and pointer temp files that are not current, not pinned, and not
// used within the grace period. An unfinished version counts as used when it was last written.
func (v sourceVersions) cleanup(pinned string) {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return
	}
	current, _ := v.currentName()
	cutoff := time.Now().Add(-sourceVersionGracePeriod)
	for _, entry := range entries {
		name := entry.Name()
		if name == current || name == filepath.Base(pinned) || !isSourceCleanupCandidate(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(v.dir, name))
	}
}

// isSourceCleanupCandidate reports whether name is a version directory or a pointer temp file. Nothing
// else in the per-source directory is ever removed.
func isSourceCleanupCandidate(name string) bool {
	return strings.HasPrefix(name, sourceVersionPrefix) || strings.HasPrefix(name, sourcePointerTempPrefix)
}

// markSourceVersionInUse sets the modification time of a version directory to now. Cleanup keeps versions
// used within the grace period. It fails when the version does not exist.
func markSourceVersionInUse(dir string) error {
	now := time.Now()
	return os.Chtimes(dir, now, now)
}

// fetchSourceVersion clones the source into a new version, completes and publishes it, and removes old
// versions and legacy clone directories. When the pointer cannot be replaced, the new version is still
// used by this process.
func (r *RemoteImporter) fetchSourceVersion(src cachedSource, versions sourceVersions) (string, error) {
	dir, err := versions.newVersionDir()
	if err != nil {
		return "", err
	}
	if err := r.populateSourceVersion(src, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	if err := versions.publish(dir); err != nil {
		log.Debug("Could not publish the cached remote import clone; this run uses it alone",
			"dir", dir, "error", err)
	}
	versions.cleanup(dir)
	removeLegacySourceDirs(r.cache.BaseDir(), src)
	return dir, nil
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

// removeLegacySourceDirs removes, best effort, the single clone directories that earlier Atmos versions
// used for this source: the one named from the URL without credentials and, when the fetch URL carries
// credentials, the one named from that URL. The latter kept the credentials in its ready marker and remote
// URL. Neither is read anymore.
func removeLegacySourceDirs(baseDir string, src cachedSource) {
	_ = os.RemoveAll(legacySourceDir(baseDir, src.cacheURI))
	if src.fetchURI != src.cacheURI {
		_ = os.RemoveAll(legacySourceDir(baseDir, src.fetchURI))
	}
}
