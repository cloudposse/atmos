// Package filelock provides cross-process advisory file locks for mutable files
// that are updated with a read-modify-write transaction.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/gofrs/flock"

	"github.com/cloudposse/atmos/pkg/perf"
)

// ErrAcquire indicates that a lock could not be acquired before the context
// was cancelled or its deadline elapsed.
var ErrAcquire = errors.New("file lock acquisition failed")

// ErrNonRegularLockFile indicates that the lock path names something other than a regular
// file, such as a directory or a FIFO. Opening a FIFO with no writer would block forever, so
// such paths are rejected before they are opened.
var ErrNonRegularLockFile = errors.New("lock path is not a regular file")

const (
	retryDelay         = 10 * time.Millisecond
	acquireErrorFormat = "%w: %w"
)

// newFlock opens the OS lock for a path. Tests replace it to hand back a lock whose file
// was swapped out between open and lock, a race too narrow to reproduce on demand.
var newFlock = flock.New

// statHeld describes the file a granted lock holds. Tests replace it to simulate a held
// descriptor that cannot be inspected.
var statHeld = func(fl *flock.Flock) (os.FileInfo, error) { return fl.Stat() }

// Lock is a cross-process advisory lock. Its path is deliberately stable and
// is never removed: callers normally use a sibling .lock file, which remains
// valid even when the protected file is atomically replaced.
type Lock struct {
	planned os.FileInfo
	path    string
}

// processLocks closes a platform-specific gap in advisory file locks: some
// operating systems associate a lock with the process rather than a file
// descriptor, so two handles opened by separate goroutines in the *same*
// process can both appear to acquire it. OS locks still protect other
// processes; this coordinator supplies the missing local reader/writer
// exclusion before taking that OS lock.
var processLocks sync.Map // map[string]*processLock

type processLock struct {
	mu      sync.Mutex
	readers int
	writer  bool
	waiters []*processLockWaiter
}

type processLockWaiter struct {
	shared  bool
	granted bool
	done    chan struct{}
}

// New creates a lock backed by path. The path is usually the protected path
// with a .lock suffix.
func New(path string) *Lock {
	defer perf.Track(nil, "filelock.New")()

	return &Lock{path: path}
}

// Path returns the lock file path.
func (l *Lock) Path() string {
	defer perf.Track(nil, "filelock.Lock.Path")()

	return l.path
}

// WithExclusive runs fn while holding an exclusive lock, or returns ErrAcquire
// when ctx finishes first. Locks are released even when fn returns an error.
func (l *Lock) WithExclusive(ctx context.Context, fn func() error) error {
	defer perf.Track(nil, "filelock.Lock.WithExclusive")()

	return l.with(ctx, false, fn)
}

// WithShared runs fn while holding a shared lock, or returns ErrAcquire when
// ctx finishes first.
func (l *Lock) WithShared(ctx context.Context, fn func() error) error {
	defer perf.Track(nil, "filelock.Lock.WithShared")()

	return l.with(ctx, true, fn)
}

func (l *Lock) with(ctx context.Context, shared bool, fn func() error) error {
	release, err := l.acquire(ctx, shared)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// Exclusive acquires an exclusive lock, waiting until ctx finishes, and returns a function that
// releases it. The returned function is idempotent. It returns ErrAcquire when ctx finishes first.
func (l *Lock) Exclusive(ctx context.Context) (release func(), err error) {
	defer perf.Track(nil, "filelock.Lock.Exclusive")()

	return l.acquire(ctx, false)
}

// TryExclusive makes a single non-blocking attempt to acquire an exclusive lock. When another
// holder (in this process or another one) has the lock, it returns acquired=false with a nil
// error. Any other failure, such as an unopenable lock file, is returned as an error.
func (l *Lock) TryExclusive() (release func(), acquired bool, err error) {
	defer perf.Track(nil, "filelock.Lock.TryExclusive")()

	releaseProcess, ok := tryProcessLock(l.path)
	if !ok {
		return nil, false, nil
	}
	fl, locked, err := tryLockCurrentFile(l.path, l.planned)
	if err != nil || !locked {
		releaseProcess()
		return nil, false, err
	}
	return releaseOnce(fl, releaseProcess), true, nil
}

// tryLockCurrentFile is the non-blocking form of lockCurrentFile: it makes one attempt per file
// the path names. When the path was replaced between open and lock, the stale lock is released
// and the new file is tried, so a granted lock always holds the file the path names now.
func tryLockCurrentFile(path string, planned os.FileInfo) (*flock.Flock, bool, error) {
	for {
		if err := checkLockFileKind(path); err != nil {
			return nil, false, err
		}
		fl := newFlock(path)
		locked, err := fl.TryLock()
		if err != nil || !locked {
			// TryLock can leave the descriptor open when it fails.
			_ = fl.Close()
			if err != nil {
				return nil, false, fmt.Errorf(acquireErrorFormat, ErrAcquire, err)
			}
			return nil, false, nil
		}
		current, err := stillNamesLockedFile(fl, path, planned)
		if err != nil {
			_ = fl.Unlock()
			return nil, false, fmt.Errorf(acquireErrorFormat, ErrAcquire, err)
		}
		if current {
			return fl, true, nil
		}
		_ = fl.Unlock()
	}
}

func (l *Lock) acquire(ctx context.Context, shared bool) (func(), error) {
	releaseProcess, processErr := acquireProcessLock(ctx, l.path, shared)
	if processErr != nil {
		return nil, fmt.Errorf(acquireErrorFormat, ErrAcquire, processErr)
	}

	fl, err := lockCurrentFile(ctx, l.path, shared, l.planned)
	if err != nil {
		releaseProcess()
		return nil, err
	}
	return releaseOnce(fl, releaseProcess), nil
}

// releaseOnce unlocks the OS lock and then the in-process coordinator, exactly once.
func releaseOnce(fl *flock.Flock, releaseProcess func()) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = fl.Unlock()
			releaseProcess()
		})
	}
}

// tryProcessLock takes the in-process exclusive lock only when it is free right now.
func tryProcessLock(path string) (func(), bool) {
	value, _ := processLocks.LoadOrStore(path, &processLock{})
	lock := value.(*processLock)
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.writer || lock.readers != 0 || len(lock.waiters) != 0 {
		return nil, false
	}
	lock.writer = true
	return func() { lock.release(false) }, true
}

// lockCurrentFile locks the file that path names when the lock is granted. Opening
// the path and locking the descriptor are separate steps, so another process can
// replace or delete the file in between: a lock on that file then excludes nobody.
// When the path no longer names the locked file, the lock is released and retried.
func lockCurrentFile(ctx context.Context, path string, shared bool, planned os.FileInfo) (*flock.Flock, error) {
	for {
		if err := checkLockFileKind(path); err != nil {
			return nil, err
		}
		fl := newFlock(path)
		var (
			locked bool
			err    error
		)
		if shared {
			locked, err = fl.TryRLockContext(ctx, retryDelay)
		} else {
			locked, err = fl.TryLockContext(ctx, retryDelay)
		}
		if err != nil || !locked {
			// A failed or abandoned attempt can leave the descriptor open.
			_ = fl.Close()
			if err != nil {
				return nil, fmt.Errorf(acquireErrorFormat, ErrAcquire, err)
			}
			return nil, fmt.Errorf("%w: %s", ErrAcquire, path)
		}
		current, err := stillNamesLockedFile(fl, path, planned)
		if err != nil {
			_ = fl.Unlock()
			return nil, fmt.Errorf(acquireErrorFormat, ErrAcquire, err)
		}
		if current {
			return fl, nil
		}
		_ = fl.Unlock()
		if ctx.Err() != nil {
			return nil, fmt.Errorf(acquireErrorFormat, ErrAcquire, ctx.Err())
		}
	}
}

// checkLockFileKind rejects a lock path that names an existing non-regular file before it is
// opened: the lock library opens the path for reading, which blocks on a FIFO with no writer
// and silently succeeds on a directory. An absent path is accepted, so the lock file is created
// as a regular file. Symlinks are followed, so a link to a regular lock file still works.
func checkLockFileKind(path string) error {
	info, err := os.Stat(path) //nolint:gosec // G703: path is the caller's lock path; only its kind is inspected.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(acquireErrorFormat, ErrAcquire, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %w: %s (%s)", ErrAcquire, ErrNonRegularLockFile, path, info.Mode().Type())
	}
	return nil
}

// stillNamesLockedFile reports whether path still names the file fl holds locked. A held file
// that cannot be described is an error: its identity cannot be confirmed, so the lock may
// exclude nobody.
func stillNamesLockedFile(fl *flock.Flock, path string, planned os.FileInfo) (bool, error) {
	held, err := statHeld(fl)
	if err != nil {
		return false, fmt.Errorf("inspect the locked file %s: %w", path, err)
	}
	if planned != nil && !os.SameFile(held, planned) {
		return false, fmt.Errorf("%w: %s changed after lock preparation; prepare the lock plan again", os.ErrInvalid, path)
	}
	// A missing path means the file was deleted while locked: not current, so retry.
	current, statErr := os.Stat(path) //nolint:gosec // G703: path is the caller's lock path, already opened by flock; only its identity is compared.
	if errors.Is(statErr, os.ErrNotExist) {
		return false, nil
	}
	if statErr != nil {
		return false, statErr // os.Stat includes the operation and pathname.
	}
	return os.SameFile(held, current), nil
}

func acquireProcessLock(ctx context.Context, path string, shared bool) (func(), error) {
	value, _ := processLocks.LoadOrStore(path, &processLock{})
	lock := value.(*processLock)
	waiter := &processLockWaiter{shared: shared, done: make(chan struct{})}

	lock.mu.Lock()
	lock.waiters = append(lock.waiters, waiter)
	lock.grantWaiters()
	lock.mu.Unlock()

	select {
	case <-waiter.done:
		return func() { lock.release(shared) }, nil
	case <-ctx.Done():
		lock.mu.Lock()
		if waiter.granted {
			lock.releaseLocked(shared)
		} else {
			for i, candidate := range lock.waiters {
				if candidate == waiter {
					lock.waiters = append(lock.waiters[:i], lock.waiters[i+1:]...)
					break
				}
			}
			lock.grantWaiters()
		}
		lock.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (l *processLock) release(shared bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.releaseLocked(shared)
}

func (l *processLock) releaseLocked(shared bool) {
	if shared {
		l.readers--
	} else {
		l.writer = false
	}
	l.grantWaiters()
}

func (l *processLock) grantWaiters() {
	if l.writer || len(l.waiters) == 0 {
		return
	}
	if !l.waiters[0].shared {
		if l.readers != 0 {
			return
		}
		waiter := l.waiters[0]
		l.waiters = l.waiters[1:]
		l.writer = true
		waiter.granted = true
		close(waiter.done)
		return
	}
	for len(l.waiters) > 0 && l.waiters[0].shared {
		waiter := l.waiters[0]
		l.waiters = l.waiters[1:]
		l.readers++
		waiter.granted = true
		close(waiter.done)
	}
}
