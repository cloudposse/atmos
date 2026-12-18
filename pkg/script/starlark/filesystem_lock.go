package starlark

import (
	"context"
	"errors"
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
	plan     *filelock.Plan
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
	// The callback keeps the caller's execution scope through ctx and its module through the
	// context value, so exec.run and friends behave the same inside as outside.
	if active, ok := t.Local(activeModuleKey).(*moduleEntry); ok {
		ctx = context.WithValue(ctx, moduleContextKey{}, active)
	}
	callback, stop := s.thread(ctx, "fs.lock", threadOutput(t))
	defer stop()
	callback.SetLocal(activeSpinnerKey, t.Local(activeSpinnerKey))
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
	for i, path := range paths {
		paths[i] = s.filesystemPath(t, path)
	}
	opts.plan, err = filelock.Prepare(s.executionScope(t).dir, paths)
	return opts, scriptLockError(err)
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

func acquireLocks(ctx context.Context, opts *lockArguments) (func(), error) {
	release, err := opts.plan.Acquire(ctx, opts.wait, opts.timeout)
	return release, scriptLockError(err)
}

func scriptLockError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var held *filelock.HeldError
	if errors.As(err, &held) {
		return withDetail(fail(errUtils.ErrFileLockHeld, "%s", held.Message), held.Detail)
	}
	return failWith(errUtils.ErrFileLockFailed, err, "%s", err)
}
