package filelock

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

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// HeldError describes a failed try or an expired wait without exposing absolute paths.
type HeldError struct {
	Message string
	Detail  string
}

func (e *HeldError) Error() string {
	defer perf.Track(nil, "filelock.HeldError.Error")()
	return e.Message
}

func (e *HeldError) Unwrap() error {
	defer perf.Track(nil, "filelock.HeldError.Unwrap")()
	return errUtils.ErrFileLockHeld
}

// Prepare resolves paths before acquisition. The directory is used for diagnostics.
func Prepare(dir string, paths []string) (*Plan, error) {
	defer perf.Track(nil, "filelock.Prepare")()
	if len(paths) == 0 {
		return nil, os.ErrInvalid
	}
	canonical, err := canonicalLockPaths(dir, paths)
	if err != nil {
		return nil, err
	}
	plan, err := planLockFiles(dir, canonical)
	if err != nil {
		return nil, err
	}
	plan.dir = dir
	return &plan, nil
}

// maxLockSymlinkHops bounds how many final-component symlinks canonicalLockPath follows, so a
// symlink loop fails instead of spinning.
const maxLockSymlinkHops = 40

// canonicalLockPaths resolves each path, follows symlinks in the parent directory (the lock file
// may not exist yet) and in the final component, and removes duplicate paths. Hard links and the
// acquisition order are left to planLockFiles.
func canonicalLockPaths(dir string, paths []string) ([]string, error) {
	seen := make(map[string]bool, len(paths))
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		canonical, err := canonicalLockPath(path)
		if err != nil {
			return nil, lockFailure(dir, path, err)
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

// Acquire takes every lock in order. On failure it releases what it already holds, in reverse.
func (p *Plan) Acquire(ctx context.Context, wait bool, timeout time.Duration) (func(), error) {
	defer perf.Track(nil, "filelock.Plan.Acquire")()
	if len(p.paths) == 0 {
		return nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var releases []func()
	releaseAll := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
		releases = nil
	}
	waitCtx := ctx
	if wait && timeout > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	for i, path := range p.paths {
		if err := p.verifyIdentity(i); err != nil {
			releaseAll()
			return nil, err
		}
		release, err := p.acquireLock(ctx, waitCtx, i, wait, timeout)
		if err != nil {
			releaseAll()
			describeHeldLock(ctx, path, err)
			return nil, err
		}
		releases = append(releases, release)
	}
	if err := p.verifyLockedFiles(); err != nil {
		releaseAll()
		return nil, err
	}
	return releaseAll, nil
}

func describeHeldLock(ctx context.Context, path string, err error) {
	var held *HeldError
	if errors.As(err, &held) {
		held.Detail = lockProcess(ctx, path)
	}
}

// A replacement can invalidate the acquisition order even without hard links.
func (p *Plan) verifyIdentity(i int) error {
	path := p.paths[i]
	id, err := lockFileIdentity(path)
	if err != nil {
		return lockFailure(p.dir, path, err)
	}
	if id != p.ids[i] {
		name := lockDisplayPath(p.dir, path)
		for _, alias := range p.aliases {
			if alias.representative == path {
				return fmt.Errorf("%w: %s changed after lock preparation and no longer covers its alias %s; prepare the lock plan again", errUtils.ErrFileLockFailed, name, lockDisplayPath(p.dir, alias.path))
			}
		}
		return fmt.Errorf("%w: %s changed after lock preparation; prepare the lock plan again", errUtils.ErrFileLockFailed, name)
	}
	return nil
}

func (p *Plan) verifyLockedFiles() error {
	for i := range p.paths {
		if err := p.verifyIdentity(i); err != nil {
			return err
		}
	}
	return verifyLockAliases(p.dir, p.aliases)
}

func (p *Plan) acquireLock(ctx, waitCtx context.Context, i int, wait bool, timeout time.Duration) (func(), error) {
	dir := p.dir
	path := p.paths[i]
	lock := New(path)
	lock.planned = p.files[i]
	if !wait {
		release, acquired, err := lock.TryExclusive()
		if err != nil {
			return nil, lockFailure(dir, path, err)
		}
		if !acquired {
			message := fmt.Sprintf("Another operation holds the lock on %s.", lockDisplayPath(dir, path))
			return nil, &HeldError{Message: message}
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
		message := fmt.Sprintf("Timed out after %s waiting for the lock on %s.", timeout, lockDisplayPath(dir, path))
		return nil, &HeldError{Message: message}
	}
	return nil, lockFailure(dir, path, err)
}

// Only shorten paths for display. Locking and alias checks need the canonical path.
func lockDisplayPath(dir, path string) string {
	// Errors before canonicalization can still use the caller’s spelling of
	// a symlinked directory (for example, /var on macOS). Match it first.
	if relative, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(relative) {
		return filepath.ToSlash(relative)
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	relative, err := filepath.Rel(dir, path)
	if err != nil {
		return filepath.Base(path)
	}
	return filepath.ToSlash(relative)
}

type pathFailure struct {
	message string
	cause   error
}

func (e *pathFailure) Error() string {
	defer perf.Track(nil, "filelock.pathFailure.Error")()
	return e.message
}

func (e *pathFailure) Unwrap() error {
	defer perf.Track(nil, "filelock.pathFailure.Unwrap")()
	return e.cause
}

func lockFailure(dir, path string, err error) error {
	name := lockDisplayPath(dir, path)
	cause := err
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return &pathFailure{message: fmt.Sprintf("Cannot lock %s: %s", name, strings.ReplaceAll(err.Error(), path, name)), cause: cause}
}

// lockFileMode is the permission of a lock file the caller creates: owner read and write only.
const lockFileMode = 0o600

// lockFileID identifies a file independently of the path that names it: the device or volume
// and the file number on it. Where the platform exposes neither, path holds the canonical path,
// so ordering and deduplication fall back to path names.
type lockFileID struct {
	volume uint64
	index  uint64
	path   string
}

func lockFileIdentity(path string) (lockFileID, error) {
	id, _, err := plannedIdentity(path)
	return id, err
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

// Plan holds the ordered files and the aliases to recheck after acquisition.
type Plan struct {
	dir     string
	paths   []string
	ids     []lockFileID
	files   []os.FileInfo
	aliases []lockAlias
}

// planLockFiles makes sure every lock file exists, then orders the files by identity so every
// caller acquires the same files in the same order, whatever paths or hard links name them.
// Ordering by path name is not enough: with a.lock and z.lock linked to one file and b.lock to
// another, one caller would take [a, b] and another [b, z], and each could wait for the other.
// Paths naming one file are locked once, through the smallest path; the others become aliases.
func planLockFiles(dir string, canonical []string) (Plan, error) {
	type entry struct {
		path string
		id   lockFileID
		file os.FileInfo
	}
	entries := make([]entry, 0, len(canonical))
	for _, path := range canonical {
		if err := ensureLockFile(path); err != nil {
			return Plan{}, lockFailure(dir, path, err)
		}
		id, file, err := plannedIdentity(path)
		if err != nil {
			return Plan{}, lockFailure(dir, path, err)
		}
		entries = append(entries, entry{path: path, id: id, file: file})
	}
	slices.SortFunc(entries, func(a, b entry) int {
		return cmp.Or(compareLockFileIDs(a.id, b.id), cmp.Compare(a.path, b.path))
	})
	var plan Plan
	for i, e := range entries {
		if i > 0 && entries[i-1].id == e.id {
			// Sorted by identity, then path: the last kept path names this file and is locked for it.
			plan.aliases = append(plan.aliases, lockAlias{path: e.path, id: e.id, representative: plan.paths[len(plan.paths)-1]})
			continue
		}
		plan.paths = append(plan.paths, e.path)
		plan.ids = append(plan.ids, e.id)
		plan.files = append(plan.files, e.file)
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
		return fmt.Errorf("%w: %s (%s)", ErrNonRegularLockFile, path, info.Mode().Type())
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
			return fmt.Errorf("%w: %s changed while the lock was being acquired, so the lock no longer covers its alias %s",
				errUtils.ErrFileLockFailed, lockDisplayPath(dir, alias.representative), lockDisplayPath(dir, alias.path))
		}
		id, err := lockFileIdentity(alias.path)
		if err != nil || id != alias.id {
			return fmt.Errorf("%w: %s changed while the lock was being acquired, so it no longer names the file locked through %s",
				errUtils.ErrFileLockFailed, lockDisplayPath(dir, alias.path), lockDisplayPath(dir, alias.representative))
		}
	}
	return nil
}
