package atmos

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxSymlinkFollows limits how many symlinks are followed while resolving one path.
const maxSymlinkFollows = 255

// resolveWithinBasePath resolves target (absolute, or relative to basePath) and reports
// whether it stays inside basePath once symlinks are followed. It returns the resolved
// path, so callers use the location that was checked rather than the name they were given.
func resolveWithinBasePath(basePath, target string) (string, bool) {
	baseAbs, ok := absoluteWithoutClean(basePath)
	if !ok {
		return "", false
	}

	// The raw target is kept uncleaned: ".." must be applied after the symlinks before it are
	// followed, as the OS does, or "link/.." would mean the parent of the link itself.
	candidate := target
	if !filepath.IsAbs(candidate) {
		candidate = baseAbs + string(filepath.Separator) + candidate
	}

	baseReal, ok := resolvePath(baseAbs)
	if !ok {
		return "", false
	}
	targetReal, ok := resolvePath(candidate)
	if !ok {
		return "", false
	}

	// Rel fails for paths on different volumes, and compares Windows paths without case.
	rel, err := filepath.Rel(baseReal, targetReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return targetReal, true
}

// absoluteWithoutClean makes p absolute against the current directory without collapsing
// "..", which filepath.Abs would do before symlinks are followed.
func absoluteWithoutClean(p string) (string, bool) {
	if filepath.IsAbs(p) {
		return p, true
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	return cwd + string(filepath.Separator) + p, true
}

// splitPathComponents splits the part of a path after its volume name into its components.
func splitPathComponents(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
}

// resolvePath resolves an absolute path one component at a time, the way the OS does: a
// symlink is replaced by its target before the components after it are applied, so ".."
// after a symlink goes to the parent of the symlink's target. Components that do not exist
// are kept as they are. A symlink whose target does not exist is resolved to that target,
// so the caller checks where it points. It fails on other errors and on symlink loops.
func resolvePath(p string) (string, bool) {
	volume := filepath.VolumeName(p)
	r := pathResolver{
		resolved: volume + string(filepath.Separator),
		pending:  splitPathComponents(p[len(volume):]),
	}
	for len(r.pending) > 0 {
		if !r.next() {
			return "", false
		}
	}
	return r.resolved, true
}

// pathResolver holds the state of resolvePath.
type pathResolver struct {
	resolved string   // The real path resolved so far.
	pending  []string // The components still to apply.
	follows  int      // The number of symlinks followed.
}

// next applies the next pending component and reports whether resolution can go on.
func (r *pathResolver) next() bool {
	component := r.pending[0]
	r.pending = r.pending[1:]

	switch component {
	case ".":
		return true
	case "..":
		r.resolved = filepath.Dir(r.resolved)
		return true
	}

	next := filepath.Join(r.resolved, component)
	info, err := os.Lstat(next)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.resolved = next
		return true
	case err != nil:
		return false
	case info.Mode()&fs.ModeSymlink == 0:
		r.resolved = next
		return true
	}
	return r.follow(next)
}

// follow replaces the symlink at link with its target: the target's components are applied
// next, from the root for an absolute target or from the link's directory otherwise.
func (r *pathResolver) follow(link string) bool {
	r.follows++
	if r.follows > maxSymlinkFollows {
		return false
	}
	target, err := os.Readlink(link)
	if err != nil {
		return false
	}
	volume := filepath.VolumeName(target)
	switch {
	case filepath.IsAbs(target):
		r.resolved = volume + string(filepath.Separator)
	case volume != "":
		// A drive-relative target such as C:dir cannot be resolved reliably.
		return false
	}
	r.pending = append(splitPathComponents(target[len(volume):]), r.pending...)
	return true
}
