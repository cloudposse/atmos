package freshness

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/cloudposse/atmos/pkg/perf"
)

// Globber resolves a glob pattern (relative to baseDir) to matching absolute file paths.
// Abstracted for testability (see mockGlobber in tests) -- the real implementation uses the
// same doublestar engine as pkg/filesystem.GetGlobMatches, rather than pkg/filematch (used by
// `atmos validate schema`'s `matches:`), because filematch.MatchFiles resolves against the
// process's current working directory with no baseDir parameter, and freshness must resolve
// relative to the step's own working directory, which can differ from process CWD. It does not
// use GetGlobMatches itself: that function caches matches for minutes, and freshness must see the
// files that exist now. A step that replaces out/a.txt with out/b.txt must record and compare
// b.txt, not the list cached before it ran.
type Globber interface {
	Glob(baseDir, pattern string) ([]string, error)
}

type defaultGlobber struct{}

// NewGlobber returns the real, production Globber.
func NewGlobber() Globber {
	defer perf.Track(nil, "freshness.NewGlobber")()

	return defaultGlobber{}
}

func (defaultGlobber) Glob(baseDir, pattern string) ([]string, error) {
	defer perf.Track(nil, "freshness.Globber.Glob")()

	full := pattern
	if !filepath.IsAbs(full) {
		full = filepath.Join(baseDir, pattern)
	}
	matches, err := globCurrent(full)
	if err != nil {
		return nil, fmt.Errorf("%w: pattern %q in %q: %w", ErrGlobInvalid, pattern, baseDir, err)
	}
	return matches, nil
}

// globCurrent resolves an absolute pattern against the file system as it is now, without a cache.
// A missing base directory (e.g. sources: point at a directory that hasn't been created yet)
// means "nothing matched," not a hard error.
func globCurrent(pattern string) ([]string, error) {
	base, cleanPattern := doublestar.SplitPattern(filepath.ToSlash(pattern))
	if _, err := os.Stat(base); err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	matches, err := doublestar.Glob(os.DirFS(base), cleanPattern)
	if err != nil {
		return nil, err
	}
	full := make([]string, 0, len(matches))
	for _, match := range matches {
		full = append(full, filepath.Join(base, match))
	}
	return full, nil
}

// globAll resolves every sources pattern against baseDir via g, returning the combined,
// sorted-by-caller-if-needed match list. Duplicate matches (two patterns matching the same file)
// are deduplicated. Directories are left out: a recursive pattern such as `src/**` also matches
// the directories it walks, and only file content determines a sources checksum.
func globAll(g Globber, baseDir string, patterns []string) ([]string, error) {
	seen := make(map[string]struct{})
	var all []string
	for _, pattern := range patterns {
		matches, err := g.Glob(baseDir, pattern)
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			if _, ok := seen[m]; ok {
				continue
			}
			if info, statErr := os.Stat(m); statErr == nil && info.IsDir() {
				continue
			}
			seen[m] = struct{}{}
			all = append(all, m)
		}
	}
	return all, nil
}
