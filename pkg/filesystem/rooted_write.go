package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/artifact/linkpath"
	"github.com/cloudposse/atmos/pkg/perf"
)

// WriteFileInRoot creates parents and writes exact bytes under an existing trusted
// directory. Pass a relative name or an absolute name under that directory.
// Existing files retain their permissions. Like os.WriteFile, this is not atomic.
// Use this for confined output, keeping caller-specific admission checks in place.
func WriteFileInRoot(dir, name string, content []byte, mode, dirMode fs.FileMode) error {
	defer perf.Track(nil, "filesystem.WriteFileInRoot")()
	root, err := openOutputRoot(dir, name)
	if err != nil {
		return err
	}
	defer root.Close()
	// Resolve absolute in-tree links, which os.Root rejects directly. Only
	// root-relative names reach either mutation, even if links change meanwhile.
	parent, leaf := filepath.Split(root.target)
	if leaf == "" {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrWriteFile, name, fs.ErrInvalid)
	}
	resolved, err := linkpath.Resolve(root.target)
	if err != nil {
		return fmt.Errorf("%w: failed to stat %s: %w", errUtils.ErrWriteFile, name, err)
	}
	relative, err := localOutput(root.base, resolved)
	if err != nil {
		return err
	}
	if err := makeOutputParents(root.Root, root.base, parent, dirMode); err != nil {
		return fmt.Errorf("%w: failed to make dirs for %s: %w", errUtils.ErrWriteFile, name, err)
	}
	if err := root.WriteFile(relative, content, mode); err != nil {
		return fmt.Errorf("%w: failed to write %s: %w", errUtils.ErrWriteFile, name, err)
	}
	return nil
}

type outputRoot struct {
	*os.Root
	base, target string
}

// openOutputRoot pins the directory before translating user paths. Both write
// policies perform every mutation through this handle or a child of it.
func openOutputRoot(dir, name string) (*outputRoot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: root %q must be an existing directory: %w", errUtils.ErrWriteFile, dir, err)
	}
	base, target, err := outputPaths(dir, name)
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("%w: %w", errUtils.ErrWriteFile, err)
	}
	return &outputRoot{Root: root, base: base, target: target}, nil
}

func outputPaths(dir, name string) (string, string, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve root: %w", err)
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return "", "", err
	}
	if filepath.IsAbs(name) {
		return base, name, nil
	}
	if !filepath.IsLocal(name) {
		return "", "", fmt.Errorf("%w: invalid relative path %q", fs.ErrInvalid, name)
	}
	// Keep parent components until the links preceding them have been resolved.
	return base, base + string(filepath.Separator) + name, nil
}

func localOutput(base, target string) (string, error) {
	rel, err := filepath.Rel(base, target)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q outside root %q", errUtils.ErrWriteFile, target, base)
	}
	return rel, nil
}

// Resolve the deepest existing parent. A dangling directory link must fail,
// not cause its missing destination to be created.
func makeOutputParents(root *os.Root, base, parent string, mode fs.FileMode) error {
	var tail string
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			rel, err := localOutput(base, resolved)
			if err != nil {
				return err
			}
			return root.MkdirAll(filepath.Join(rel, tail), mode)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		path := strings.TrimRightFunc(parent, func(r rune) bool { return r == '/' || r == filepath.Separator })
		if _, statErr := os.Lstat(path); !errors.Is(statErr, fs.ErrNotExist) {
			return err
		}
		dir, part := filepath.Split(path)
		if part == "" || part == ".." {
			return err
		}
		// Join only the missing suffix. A dot is a no-op, while a parent
		// component must never be collapsed across an unresolved link.
		parent, tail = dir, filepath.Join(part, tail)
	}
}
