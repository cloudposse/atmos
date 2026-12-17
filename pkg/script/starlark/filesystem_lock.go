package starlark

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/terminal"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// lockArguments are the validated arguments of fs.lock.
type lockArguments struct {
	dir      string
	paths    []string
	aliases  []lockAlias
	function starlark.Callable
	args     starlark.Tuple
	kwargs   []starlark.Tuple
	wait     bool
	timeout  time.Duration
}

// lockBeforeAcquireHook, when set by a test, runs after the lock files are planned and before
// any lock is taken, so a test can change a path in between.
var lockBeforeAcquireHook func()

// lockFiles implements fs.lock(paths, function, args=, kwargs=, wait=False, timeout=). It holds an
// exclusive advisory lock on every named file while function runs and returns its result. Locks
// are taken in file-identity order so scripts locking the same files never deadlock, whatever
// paths name them, and function gets its own defer stack that runs before the locks are released.
func (s *session) lockFiles(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	opts, err := s.lockArguments(t, b, args, kwargs)
	if err != nil {
		return nil, err
	}
	ctx := threadContext(t)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if lockBeforeAcquireHook != nil {
		lockBeforeAcquireHook()
	}
	release, err := s.acquireScriptLocks(ctx, t, &opts)
	if err != nil {
		return nil, err
	}
	if err := verifyLockAliases(opts.dir, opts.aliases); err != nil {
		release()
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
	canonical, err := canonicalLockPaths(s, t, paths)
	if err != nil {
		return opts, err
	}
	opts.dir = s.executionScope(t).dir
	plan, err := planLockFiles(opts.dir, canonical)
	if err != nil {
		return opts, err
	}
	opts.paths, opts.aliases = plan.paths, plan.aliases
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
// may not exist yet) and in the final component, and removes duplicate paths. Hard links and the
// acquisition order are left to planLockFiles.
func canonicalLockPaths(s *session, t *starlark.Thread, paths []string) ([]string, error) {
	seen := make(map[string]bool, len(paths))
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		resolved := s.filesystemPath(t, path)
		canonical, err := canonicalLockPath(resolved)
		if err != nil {
			return nil, lockFailure(s.executionScope(t).dir, resolved, err)
		}
		if !seen[canonical] {
			seen[canonical] = true
			result = append(result, canonical)
		}
	}
	return result, nil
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

// Finish the wait indicator before the callback takes over the terminal.
// Nonblocking attempts and captured or parallel scripts never start a renderer.
func (s *session) acquireScriptLocks(ctx context.Context, t *starlark.Thread, opts *lockArguments) (func(), error) {
	if !opts.wait || !s.ownsTerminal(t) || ci.IsCI() {
		return acquireLocks(ctx, opts)
	}
	term := terminal.New()
	if !term.IsTTY(terminal.Stdout) || !term.IsTTY(terminal.Stderr) {
		return acquireLocks(ctx, opts)
	}
	activity := spinner.New("Waiting for file lock")
	activity.SetInterruptHandler(s.interrupt.request)
	return acquireWithProgress(ctx, opts, activity)
}

func acquireWithProgress(ctx context.Context, opts *lockArguments, activity interface {
	Start()
	Stop()
},
) (func(), error) {
	activity.Start()
	defer activity.Stop()
	return acquireLocks(ctx, opts)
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
			return nil, lockFailure(opts.dir, path, err)
		}
		if !acquired {
			err := fail(errUtils.ErrFileLockHeld, "Another operation holds the lock on %s.", lockDisplayPath(opts.dir, path))
			return nil, withDetail(err, lockProcess(ctx, path))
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
		err := fail(errUtils.ErrFileLockHeld, "Timed out after %s waiting for the lock on %s.", opts.timeout, lockDisplayPath(opts.dir, path))
		return nil, withDetail(err, lockProcess(ctx, path))
	}
	return nil, lockFailure(opts.dir, path, err)
}

// Only shorten paths for display. Locking and alias checks need the canonical path.
func lockDisplayPath(dir, path string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	relative, err := filepath.Rel(dir, path)
	if err != nil {
		return filepath.Base(path)
	}
	return filepath.ToSlash(relative)
}

func lockFailure(dir, path string, err error) error {
	name := lockDisplayPath(dir, path)
	reason := strings.ReplaceAll(err.Error(), path, name)
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		reason = pathErr.Err.Error()
	}
	return failWith(errUtils.ErrFileLockFailed, err, "Cannot lock %s: %s", name, reason)
}

// lockFileMode is the permission of a lock file fs.lock creates: owner read and write only.
const lockFileMode = 0o600

// lockFileID identifies a file independently of the path that names it: the device or volume
// and the file number on it. Where the platform exposes neither, path holds the canonical path,
// so ordering and deduplication fall back to path names.
type lockFileID struct {
	volume uint64
	index  uint64
	path   string
}

func compareLockFileIDs(a, b lockFileID) int {
	return cmp.Or(cmp.Compare(a.volume, b.volume), cmp.Compare(a.index, b.index), cmp.Compare(a.path, b.path))
}

// lockAlias is a path dropped because it names the same file as a locked path, with the identity
// both had then and the representative path locked in its place. Both are checked again before
// the function runs.
type lockAlias struct {
	path           string
	id             lockFileID
	representative string
}

// lockPlan is the files fs.lock acquires, in acquisition order, and the aliases dropped for them.
type lockPlan struct {
	paths   []string
	aliases []lockAlias
}

// planLockFiles makes sure every lock file exists, then orders the files by identity so every
// caller acquires the same files in the same order, whatever paths or hard links name them.
// Ordering by path name is not enough: with a.lock and z.lock linked to one file and b.lock to
// another, one caller would take [a, b] and another [b, z], and each could wait for the other.
// Paths naming one file are locked once, through the smallest path; the others become aliases.
func planLockFiles(dir string, canonical []string) (lockPlan, error) {
	type entry struct {
		path string
		id   lockFileID
	}
	entries := make([]entry, 0, len(canonical))
	for _, path := range canonical {
		if err := ensureLockFile(path); err != nil {
			return lockPlan{}, lockFailure(dir, path, err)
		}
		id, err := lockFileIdentity(path)
		if err != nil {
			return lockPlan{}, lockFailure(dir, path, err)
		}
		entries = append(entries, entry{path: path, id: id})
	}
	slices.SortFunc(entries, func(a, b entry) int {
		return cmp.Or(compareLockFileIDs(a.id, b.id), cmp.Compare(a.path, b.path))
	})
	var plan lockPlan
	for i, e := range entries {
		if i > 0 && entries[i-1].id == e.id {
			// Sorted by identity, then path: the last kept path names this file and is locked for it.
			plan.aliases = append(plan.aliases, lockAlias{path: e.path, id: e.id, representative: plan.paths[len(plan.paths)-1]})
			continue
		}
		plan.paths = append(plan.paths, e.path)
	}
	return plan, nil
}

// ensureLockFile creates an absent lock file with owner-only permissions, so its identity is
// known before any lock is taken, and refuses a path that names a non-regular file, as the lock
// library does: opening a FIFO can block and a directory cannot be locked as a file.
func ensureLockFile(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, lockFileMode)
		if createErr == nil {
			return file.Close()
		}
		if !errors.Is(createErr, os.ErrExist) {
			return createErr
		}
		// Another caller created it first; inspect what is there now.
		info, err = os.Stat(path)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s (%s)", filelock.ErrNonRegularLockFile, path, info.Mode().Type())
	}
	return nil
}

// verifyLockAliases checks, after every lock is held, that each dropped alias and the
// representative locked in its place still name the file both named when the alias was dropped.
// The lock library guarantees that a granted lock holds the file its path names at that moment,
// so the representative's identity now is the identity of the file actually held. An alias
// replaced in between names a file nobody locked, and a representative replaced in between means
// the held file is not the one the alias names; either way running the function would leave the
// alias's file unprotected.
func verifyLockAliases(dir string, aliases []lockAlias) error {
	for _, alias := range aliases {
		held, err := lockFileIdentity(alias.representative)
		if err != nil || held != alias.id {
			return fail(errUtils.ErrFileLockFailed, "fs.lock: %s changed while the lock was being acquired, so the lock no longer covers its alias %s",
				lockDisplayPath(dir, alias.representative), lockDisplayPath(dir, alias.path))
		}
		id, err := lockFileIdentity(alias.path)
		if err != nil || id != alias.id {
			return fail(errUtils.ErrFileLockFailed, "fs.lock: %s changed while the lock was being acquired, so it no longer names the file locked through %s",
				lockDisplayPath(dir, alias.path), lockDisplayPath(dir, alias.representative))
		}
	}
	return nil
}
