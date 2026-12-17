package freshness

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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

// globMetaChars are the characters that make a pattern a wildcard rather than a literal path.
const globMetaChars = "*?[{"

// globAll resolves every inputs.sources pattern against baseDir via g, returning the combined
// match list of files only. Duplicate matches (two patterns matching the same file) are
// deduplicated. A match that is a directory is dropped, so `dir/**` covers the files beneath
// the directory and the content hasher is never handed a directory. A pattern that names a
// directory with no wildcard (`dir` or `dir/`) means every file beneath it, recursively.
func globAll(g Globber, baseDir string, patterns []string) ([]string, error) {
	seen := make(map[string]struct{})
	var all []string
	add := func(path string) {
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		all = append(all, path)
	}
	for _, pattern := range patterns {
		matches, err := g.Glob(baseDir, pattern)
		if err != nil {
			return nil, err
		}
		literal := !strings.ContainsAny(pattern, globMetaChars)
		for _, m := range matches {
			if !isDir(m) {
				add(m)
				continue
			}
			if !literal {
				continue
			}
			if err := walkFiles(m, add); err != nil {
				return nil, err
			}
		}
	}
	return all, nil
}

// isDir reports whether path exists and is a directory (following symlinks). A path that cannot
// be stat'd is not a directory: missing is a signal, not a failure, in this package.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// walkFiles calls add for every file beneath root, recursively. Symlinks are not traversed
// (filepath.WalkDir does not follow them); a symlink entry is reported as a file unless it
// resolves to a directory.
func walkFiles(root string, add func(string)) error {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || isDir(path) {
			return nil
		}
		add(path)
		return nil
	})
	if err != nil {
		return fmt.Errorf("%w: walking directory %q: %w", ErrGlobInvalid, root, err)
	}
	return nil
}
