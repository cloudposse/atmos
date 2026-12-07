package starlark

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/filelock"
)

// lockArguments are the validated arguments of fs.lock.
type lockArguments struct {
	paths    []string
	function starlark.Callable
	args     starlark.Tuple
	kwargs   []starlark.Tuple
	wait     bool
	timeout  time.Duration
}

// lockFiles implements fs.lock(paths, function, args=, kwargs=, wait=False, timeout=). It holds an
// exclusive advisory lock on every named file while function runs and returns its result. Locks
// are taken in sorted canonical order so scripts locking the same set never deadlock, and function
// gets its own defer stack that runs before the locks are released.
func (s *session) lockFiles(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	opts, err := s.lockArguments(t, b, args, kwargs)
	if err != nil {
		return nil, err
	}
	ctx := threadContext(t)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := acquireLocks(ctx, &opts)
	if err != nil {
		return nil, err
	}
	// The callback keeps the caller's execution scope through ctx and its module through the
	// context value, so exec.run and friends behave the same inside as outside.
	if active, ok := t.Local(activeModuleKey).(*moduleEntry); ok {
		ctx = context.WithValue(ctx, moduleContextKey{}, active)
	}
	callback, stop := s.thread(ctx, "fs.lock", threadOutput(t))
	defer stop()
	callback.SetLocal(stepLibraryKey, forkSteps(threadSteps(t)))
	value, callErr := starlark.Call(callback, opts.function, opts.args, opts.kwargs)
	// Cleanup deferred inside the function runs while the locks are still held.
	callErr = s.runDeferred(ctx, callback, callErr)
	release()
	if callErr != nil {
		return nil, callErr
	}
	return value, nil
}

func (s *session) lockArguments(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (lockArguments, error) {
	var (
		opts                 lockArguments
		pathsValue           starlark.Value
		positional, keywords starlark.Value = starlark.None, starlark.None
		timeout              string
	)
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "paths", &pathsValue, "function", &opts.function,
		"args?", &positional, "kwargs?", &keywords, "wait?", &opts.wait, "timeout?", &timeout); err != nil {
		return opts, err
	}
	paths, err := lockPaths(pathsValue)
	if err != nil {
		return opts, err
	}
	if err = fillLockCallArgs(&opts, positional, keywords); err != nil {
		return opts, err
	}
	if opts.timeout, err = parseLockTimeout(timeout, opts.wait); err != nil {
		return opts, err
	}
	if opts.paths, err = canonicalLockPaths(s, t, paths); err != nil {
		return opts, err
	}
	return opts, nil
}

// fillLockCallArgs converts the positional and keyword arguments passed through to the callback.
func fillLockCallArgs(opts *lockArguments, positional, keywords starlark.Value) error {
	if positional != starlark.None {
		values, err := sequence(positional)
		if err != nil {
			return err
		}
		opts.args = starlark.Tuple(values)
	}
	var err error
	opts.kwargs, err = taskKeywords(keywords)
	return err
}

// parseLockTimeout parses the optional timeout, which is only meaningful together with wait=True.
func parseLockTimeout(timeout string, wait bool) (time.Duration, error) {
	if timeout == "" {
		return 0, nil
	}
	if !wait {
		return 0, invalidArg("fs.lock: timeout requires wait=True")
	}
	parsed, err := duration.ParseString(timeout)
	if err != nil || parsed <= 0 {
		return 0, invalidArg("fs.lock: timeout %q must be a positive duration such as \"30s\" or \"5m\"", timeout)
	}
	return parsed, nil
}

// lockPaths accepts one path string or a non-empty list of path strings.
func lockPaths(value starlark.Value) ([]string, error) {
	if str, ok := value.(starlark.String); ok {
		value = starlark.NewList([]starlark.Value{str})
	}
	paths, err := stringSequence(value, "paths")
	if err != nil {
		return nil, invalidArg("fs.lock: paths must be a string or a list of strings")
	}
	if len(paths) == 0 {
		return nil, invalidArg("fs.lock: paths must not be empty")
	}
	for _, path := range paths {
		if path == "" {
			return nil, invalidArg("fs.lock: paths must not contain an empty path")
		}
	}
	return paths, nil
}

// maxLockSymlinkHops bounds how many final-component symlinks canonicalLockPath follows, so a
// symlink loop fails instead of spinning.
const maxLockSymlinkHops = 40

// canonicalLockPaths resolves each path, follows symlinks in the parent directory (the lock file
// may not exist yet) and in the final component, removes duplicates, including hard links to one
// existing file, and sorts so every script acquires in the same order.
func canonicalLockPaths(s *session, t *starlark.Thread, paths []string) ([]string, error) {
	seen := make(map[string]bool, len(paths))
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		canonical, err := canonicalLockPath(s.filesystemPath(t, path))
		if err != nil {
			return nil, failWith(errUtils.ErrFileLockFailed, err, "fs.lock: cannot resolve %s: %s", path, err)
		}
		if !seen[canonical] {
			seen[canonical] = true
			result = append(result, canonical)
		}
	}
	sort.Strings(result)
	return dedupeLockFiles(result), nil
}

// dedupeLockFiles drops a sorted path that names the same existing file as an earlier one, such
// as a hard link to it, keeping the first in sorted order so every script picks the same path.
// Locking one file twice would conflict with itself. An absent path keeps its canonical form.
func dedupeLockFiles(paths []string) []string {
	kept := make([]string, 0, len(paths))
	var files []os.FileInfo
	for _, path := range paths {
		info, err := os.Stat(path)
		if err == nil && containsSameFile(files, info) {
			continue
		}
		if err == nil {
			files = append(files, info)
		}
		kept = append(kept, path)
	}
	return kept
}

func containsSameFile(files []os.FileInfo, info os.FileInfo) bool {
	for _, file := range files {
		if os.SameFile(file, info) {
			return true
		}
	}
	return false
}

// canonicalLockPath resolves symlinks in the parent directory and then in the final component,
// so a lock file reached through a link and directly maps to one path. A final component that
// does not exist stays valid: only its parent must resolve. A dangling link resolves to its
// target, which the lock then creates.
func canonicalLockPath(resolved string) (string, error) {
	for range maxLockSymlinkHops {
		dir, err := filepath.EvalSymlinks(filepath.Dir(resolved))
		if err != nil {
			return "", err
		}
		canonical := filepath.Join(dir, filepath.Base(resolved))
		if !isSymlink(canonical) {
			// Absent, or not a link: the parent resolution is the canonical form.
			return canonical, nil
		}
		target, err := os.Readlink(canonical)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		resolved = target
	}
	return "", errUtils.ErrFileLockSymlinkLoop
}

// isSymlink reports whether path exists and is a symbolic link. An absent path is not one.
func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// acquireLocks takes every lock in order. On failure it releases what it already holds, in reverse.
func acquireLocks(ctx context.Context, opts *lockArguments) (func(), error) {
	var releases []func()
	releaseAll := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
		releases = nil
	}
	waitCtx := ctx
	if opts.wait && opts.timeout > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, opts.timeout)
		defer cancel()
	}
	for _, path := range opts.paths {
		release, err := acquireLock(ctx, waitCtx, path, opts)
		if err != nil {
			releaseAll()
			return nil, err
		}
		releases = append(releases, release)
	}
	return releaseAll, nil
}

func acquireLock(ctx, waitCtx context.Context, path string, opts *lockArguments) (func(), error) {
	lock := filelock.New(path)
	if !opts.wait {
		release, acquired, err := lock.TryExclusive()
		if err != nil {
			return nil, lockFailure(path, err)
		}
		if !acquired {
			return nil, withHint(fail(errUtils.ErrFileLockHeld, "fs.lock: %s is locked by another holder", path),
				"Use wait=True, optionally with timeout=, to wait for the lock.")
		}
		return release, nil
	}
	release, err := lock.Exclusive(waitCtx)
	if err == nil {
		return release, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return nil, fail(errUtils.ErrFileLockHeld, "fs.lock: timed out after %s waiting for %s", opts.timeout, path)
	}
	return nil, lockFailure(path, err)
}

func lockFailure(path string, err error) error {
	return failWith(errUtils.ErrFileLockFailed, err, "fs.lock: cannot lock %s: %s", path, err)
}
