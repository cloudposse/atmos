package atmos

import (
	"path/filepath"
	"strings"
)

// resolveWithinBasePath resolves target (absolute, or relative to basePath) and reports
// whether it stays inside basePath once symlinks are followed. It returns the resolved
// path, so callers use the location that was checked rather than the name they were given.
func resolveWithinBasePath(basePath, target string) (string, bool) {
	baseAbs, err := filepath.Abs(basePath)
	if err != nil {
		return "", false
	}

	candidate := target
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(baseAbs, candidate)
	}
	candidate = filepath.Clean(candidate)

	baseReal := resolveExistingPrefix(baseAbs)
	targetReal := resolveExistingPrefix(candidate)

	// Rel fails for paths on different volumes, and compares Windows paths without case.
	rel, err := filepath.Rel(baseReal, targetReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return targetReal, true
}

// resolveExistingPrefix follows symlinks in the longest leading part of p that exists and
// appends the rest unchanged, so a path that does not exist yet is still resolved through
// a symlinked parent directory.
func resolveExistingPrefix(p string) string {
	current, rest := p, ""
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return p
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}
