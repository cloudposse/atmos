// Package cachepaths holds the names used in the cache of remote stack imports that other packages need. It
// has no heavy dependencies, so the CI cache can use it.
package cachepaths

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// DownloadPrefix starts the name of everything downloaded for one import. A hash of the import follows it.
	DownloadPrefix = ".download."
	// ClonesDirSuffix ends the name of the directory that holds the cached versions of one source.
	ClonesDirSuffix = ".clones"
	// LockName is the lock file in that directory.
	LockName = "lock"
	// LeasesDirName is the directory in it that holds the leases of running processes.
	LeasesDirName = "leases"
)

// clonesDirName matches the name of the directory that holds the cached versions of one source.
var clonesDirName = regexp.MustCompile("^" + regexp.QuoteMeta(DownloadPrefix) + "[0-9a-f]{16}" + regexp.QuoteMeta(ClonesDirSuffix) + "$")

// IsRunState reports whether rel, a relative path, is the lock file or the leases directory of a cached source,
// or lies in that leases directory. These files belong to running processes: they mean nothing in a copy of the
// cache, and on Windows they cannot be read while a process has them locked.
//
// Only the outermost source directory counts. What lies in its versions is the content of the imported source,
// whatever its files are named.
func IsRunState(rel string) bool {
	defer perf.Track(nil, "cachepaths.IsRunState")()

	parts := strings.Split(path.Clean(filepath.ToSlash(rel)), "/")
	for i, part := range parts[:len(parts)-1] {
		if !clonesDirName.MatchString(part) {
			continue
		}
		child := parts[i+1]
		return child == LeasesDirName || (child == LockName && i+2 == len(parts))
	}
	return false
}
