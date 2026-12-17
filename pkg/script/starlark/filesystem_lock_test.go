package starlark

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	cockroach "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/script"
)

// lockDir returns a temporary directory with symlinks resolved, so paths match what fs.lock
// canonicalizes to (the in-process lock coordinator is keyed by path).
func lockDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return dir
}

func runLockScript(ctx context.Context, dir, source string, env map[string]string) (script.Result, error) {
	return New().Execute(ctx, script.Spec{WorkingDirectory: dir, Source: source, Env: env})
}

// holdLock keeps path locked until the returned release function runs.
func holdLock(t *testing.T, path string) func() {
	t.Helper()
	release, err := filelock.New(path).Exclusive(t.Context())
	require.NoError(t, err)
	var released bool
	t.Cleanup(func() {
		if !released {
			release()
		}
	})
	return func() {
		released = true
		release()
	}
}

func requireLockFree(t *testing.T, path string) {
	t.Helper()
	release, acquired, err := filelock.New(path).TryExclusive()
	require.NoError(t, err)
	require.True(t, acquired, "%s should be unlocked", path)
	release()
}

func TestFSLockReturnsFunctionResultWithArguments(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	result, err := runLockScript(t.Context(), dir, `
def work(a, b=0):
    return a + b
output = fs.lock("state.lock", work, args=[1], kwargs={"b": 2})
`, nil)
	require.NoError(t, err)
	assert.Equal(t, "3", result.Value)
	info, statErr := os.Stat(filepath.Join(dir, "state.lock"))
	require.NoError(t, statErr, "relative lock paths resolve against the working directory")
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	requireLockFree(t, filepath.Join(dir, "state.lock"))
}

func TestFSLockHeldDuringFunctionAndDeferredCleanup(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	env := map[string]string{"LOCK": filepath.Join(dir, "a.lock")}

	// A nested try on the same file fails while the function runs.
	_, err := runLockScript(t.Context(), dir, `fs.lock(env["LOCK"], lambda: fs.lock(env["LOCK"], lambda: 1))`, env)
	require.ErrorIs(t, err, errUtils.ErrFileLockHeld)
	requireLockFree(t, env["LOCK"])

	// A call deferred inside the function still holds the lock; the lock is released afterwards.
	_, err = runLockScript(t.Context(), dir, `
def check():
    fs.lock(env["LOCK"], lambda: 1)

def work():
    defer(check)
    return 1

fs.lock(env["LOCK"], work)
`, env)
	require.ErrorIs(t, err, errUtils.ErrFileLockHeld)
	requireLockFree(t, env["LOCK"])

	// Once the call returns, the same script can lock the file again.
	result, err := runLockScript(t.Context(), dir, `
fs.lock(env["LOCK"], lambda: 1)
output = fs.lock(env["LOCK"], lambda: 2)
`, env)
	require.NoError(t, err)
	assert.Equal(t, "2", result.Value)
}

func TestFSLockReleasesAfterFunctionFailure(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	path := filepath.Join(dir, "fail.lock")
	_, err := runLockScript(t.Context(), dir, `fs.lock(env["LOCK"], lambda: fail("boom"))`, map[string]string{"LOCK": path})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
	requireLockFree(t, path)
}

func TestFSLockContentionReleasesPartialAcquisitions(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	first, second := filepath.Join(dir, "a.lock"), filepath.Join(dir, "b.lock")
	holdLock(t, second)

	_, err := runLockScript(t.Context(), dir, `fs.lock([env["B"], env["A"]], lambda: fail("must not run"))`,
		map[string]string{"A": first, "B": second})
	require.ErrorIs(t, err, errUtils.ErrFileLockHeld)
	assert.Contains(t, err.Error(), filepath.Base(second))
	requireLockFree(t, first)
}

func TestFSLockDeduplicatesPathsAndAliases(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	real := filepath.Join(dir, "real")
	require.NoError(t, os.Mkdir(real, 0o700))
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	result, err := runLockScript(t.Context(), dir, `
output = fs.lock(["x.lock", "./x.lock", "real/y.lock", "alias/y.lock"], lambda: "ok")
`, nil)
	require.NoError(t, err)
	assert.Equal(t, "ok", result.Value)
	requireLockFree(t, filepath.Join(real, "y.lock"))
}

// TestFSLockDeduplicatesFinalSymlink verifies that a lock file reached through a symlink and
// directly is locked once. Locking it twice would self-deadlock with wait=True and report
// contention without it.
func TestFSLockDeduplicatesFinalSymlink(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	real := filepath.Join(dir, "real.lock")
	require.NoError(t, os.WriteFile(real, nil, 0o600))
	if err := os.Symlink(real, filepath.Join(dir, "alias.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// A dangling link to a lock file that does not exist yet must also resolve to its target.
	if err := os.Symlink("later.lock", filepath.Join(dir, "pending.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, source := range []string{
		`output = fs.lock(["alias.lock", "real.lock", "pending.lock", "later.lock"], lambda: "ok")`,
		`output = fs.lock(["alias.lock", "real.lock", "pending.lock", "later.lock"], lambda: "ok", wait=True, timeout="2s")`,
	} {
		result, err := runLockScript(t.Context(), dir, source, nil)
		require.NoError(t, err, source)
		assert.Equal(t, "ok", result.Value)
	}
	requireLockFree(t, real)
}

// TestFSLockDeduplicatesHardLinks verifies that two lock paths naming the same existing file
// through hard links are locked once. Locking both would self-deadlock with wait=True and report
// contention without it.
func TestFSLockDeduplicatesHardLinks(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	first := filepath.Join(dir, "a.lock")
	require.NoError(t, os.WriteFile(first, nil, 0o600))
	if err := os.Link(first, filepath.Join(dir, "b.lock")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	for _, source := range []string{
		`output = fs.lock(["b.lock", "a.lock", "absent.lock"], lambda: "ok")`,
		`output = fs.lock(["b.lock", "a.lock", "absent.lock"], lambda: "ok", wait=True, timeout="2s")`,
	} {
		result, err := runLockScript(t.Context(), dir, source, nil)
		require.NoError(t, err, source)
		assert.Equal(t, "ok", result.Value)
	}
	requireLockFree(t, first)
	requireLockFree(t, filepath.Join(dir, "absent.lock"))
}

func TestFSLockRejectsSymlinkLoop(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	if err := os.Symlink("b.lock", filepath.Join(dir, "a.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink("a.lock", filepath.Join(dir, "b.lock")))
	_, err := runLockScript(t.Context(), dir, `fs.lock("a.lock", lambda: 1)`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
	assert.ErrorIs(t, err, errUtils.ErrFileLockSymlinkLoop)
}

func TestFSLockContentionDiagnostic(t *testing.T) {
	t.Parallel()
	root := lockDir(t)
	dir := filepath.Join(root, "examples", "atlantis")
	path := filepath.Join(root, ".context", "atlantis-local", "lifecycle.lock")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	holdLock(t, path)

	const relative = "../../.context/atlantis-local/lifecycle.lock"
	for _, input := range []string{path, relative} {
		_, err := runLockScript(t.Context(), dir, `fs.lock(env["LOCK"], lambda: 1)`, map[string]string{"LOCK": input})
		require.ErrorIs(t, err, errUtils.ErrFileLockHeld)
		assert.ErrorIs(t, err, errUtils.ErrStarlark)
		assert.NotErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
		assert.EqualError(t, err, "Another operation holds the lock on "+relative+".")
		assert.NotContains(t, strings.Join(cockroach.GetAllDetails(err), "\n"), "Traceback")
		assert.Equal(t, []string{"Wait for the other operation to finish, then try again."}, cockroach.GetAllHints(err))
	}
}

func TestFSLockWaitTimesOut(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	path := filepath.Join(dir, "busy.lock")
	holdLock(t, path)

	start := time.Now()
	_, err := runLockScript(t.Context(), dir, `fs.lock(env["LOCK"], lambda: 1, wait=True, timeout="100ms")`, map[string]string{"LOCK": path})
	require.ErrorIs(t, err, errUtils.ErrFileLockHeld)
	assert.EqualError(t, err, "Timed out after 100ms waiting for the lock on busy.lock.")
	assert.NotContains(t, strings.Join(cockroach.GetAllDetails(err), "\n"), "Traceback")
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
}

func TestFSLockWaitSucceedsAfterRelease(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	path := filepath.Join(dir, "later.lock")
	release := holdLock(t, path)
	go func() {
		time.Sleep(150 * time.Millisecond)
		release()
	}()
	result, err := runLockScript(t.Context(), dir, `output = fs.lock(env["LOCK"], lambda: "got it", wait=True, timeout="10s")`, map[string]string{"LOCK": path})
	require.NoError(t, err)
	assert.Equal(t, "got it", result.Value)
}

func TestFSLockWaitHonorsCancellation(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	path := filepath.Join(dir, "cancel.lock")
	holdLock(t, path)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := runLockScript(ctx, dir, `fs.lock(env["LOCK"], lambda: 1, wait=True)`, map[string]string{"LOCK": path})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, errUtils.ErrFileLockHeld)
}

func TestFSLockCannotCreateLockFile(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	_, err := runLockScript(t.Context(), dir, `fs.lock("missing/dir/x.lock", lambda: 1)`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
	require.NotErrorIs(t, err, errUtils.ErrFileLockHeld)
	assert.NotContains(t, err.Error(), dir)

	_, err = runLockScript(t.Context(), dir, `fs.lock("missing/dir/x.lock", lambda: 1, wait=True, timeout="1s")`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
}

func TestFSLockInvalidArguments(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	for _, source := range []string{
		`fs.lock([], lambda: 1)`,
		`fs.lock("", lambda: 1)`,
		`fs.lock([""], lambda: 1)`,
		`fs.lock(42, lambda: 1)`,
		`fs.lock([1], lambda: 1)`,
		`fs.lock("x.lock", "not callable")`,
		`fs.lock("x.lock", lambda: 1, timeout="1s")`,
		`fs.lock("x.lock", lambda: 1, wait=True, timeout="soon")`,
		`fs.lock("x.lock", lambda: 1, wait=True, timeout="0s")`,
		`fs.lock("x.lock", lambda: 1, args=5)`,
		`fs.lock("x.lock", lambda: 1, kwargs=[1])`,
	} {
		_, err := runLockScript(t.Context(), dir, source, nil)
		require.Error(t, err, source)
	}
	require.NoFileExists(t, filepath.Join(dir, "x.lock"))
}

func TestFSLockCancelledBeforeStart(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := runLockScript(ctx, dir, `fs.lock("x.lock", lambda: 1)`, nil)
	require.ErrorIs(t, err, context.Canceled)
}

// hardLinkedLockFiles creates a.lock and z.lock as hard links to one file and b.lock as another,
// so sorting by path name orders the shared file first for one set and last for the other.
func hardLinkedLockFiles(t *testing.T) string {
	t.Helper()
	dir := lockDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.lock"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.lock"), nil, 0o600))
	if err := os.Link(filepath.Join(dir, "a.lock"), filepath.Join(dir, "z.lock")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	return dir
}

// TestFSLockOrdersByFileIdentity verifies that the acquisition order depends on which files the
// paths name, not on their names, so callers reaching the same files through different hard
// links acquire them in the same order.
func TestFSLockOrdersByFileIdentity(t *testing.T) {
	t.Parallel()
	dir := hardLinkedLockFiles(t)
	identities := func(names ...string) []lockFileID {
		paths := make([]string, 0, len(names))
		for _, name := range names {
			paths = append(paths, filepath.Join(dir, name))
		}
		plan, err := planLockFiles(dir, paths)
		require.NoError(t, err)
		ids := make([]lockFileID, 0, len(plan.paths))
		for _, path := range plan.paths {
			id, err := lockFileIdentity(path)
			require.NoError(t, err)
			ids = append(ids, id)
		}
		return ids
	}
	first, second := identities("a.lock", "b.lock"), identities("z.lock", "b.lock")
	require.Len(t, first, 2)
	assert.Equal(t, first, second, "both callers must acquire the shared files in one order")
}

// TestFSLockHardLinkedCallersDoNotDeadlock runs two callers that lock the same two files through
// different hard links. With name-ordered acquisition they take the files in opposite orders and
// deadlock until the timeout; with identity order every attempt succeeds.
func TestFSLockHardLinkedCallersDoNotDeadlock(t *testing.T) {
	t.Parallel()
	dir := hardLinkedLockFiles(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, source := range []string{
		`[fs.lock(["a.lock", "b.lock"], lambda: 1, wait=True, timeout="5s") for _ in range(50)]`,
		`[fs.lock(["z.lock", "b.lock"], lambda: 1, wait=True, timeout="5s") for _ in range(50)]`,
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := runLockScript(t.Context(), dir, source, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}

// TestFSLockRejectsAliasChangedDuringAcquire verifies that a path dropped as an alias of a locked
// file is checked again before the function runs: when it was replaced in between, the function
// does not run, every lock is released, and the error names the alias. It is not parallel
// because it sets the package-level lock test hook.
func TestFSLockRejectsAliasChangedDuringAcquire(t *testing.T) {
	dir := lockDir(t)
	kept, alias := filepath.Join(dir, "a.lock"), filepath.Join(dir, "b.lock")
	require.NoError(t, os.WriteFile(kept, nil, 0o600))
	if err := os.Link(kept, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	lockBeforeAcquireHook = func() {
		require.NoError(t, os.Remove(alias))
		require.NoError(t, os.WriteFile(alias, nil, 0o600))
	}
	t.Cleanup(func() { lockBeforeAcquireHook = nil })

	_, err := runLockScript(t.Context(), dir, `fs.lock(["b.lock", "a.lock"], lambda: fail("must not run"))`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
	assert.Contains(t, err.Error(), filepath.Base(alias))
	assert.Contains(t, err.Error(), "changed while the lock was being acquired")
	assert.NotContains(t, err.Error(), "must not run")
	requireLockFree(t, kept)
	requireLockFree(t, alias)

	// Without a change the alias check passes.
	lockBeforeAcquireHook = nil
	require.NoError(t, os.Remove(alias))
	require.NoError(t, os.Link(kept, alias))
	result, err := runLockScript(t.Context(), dir, `output = fs.lock(["b.lock", "a.lock"], lambda: "ok")`, nil)
	require.NoError(t, err)
	assert.Equal(t, "ok", result.Value)
}

// TestFSLockRejectsRepresentativeChangedDuringAcquire verifies that the path actually locked for a
// group of aliases is checked too: when a.lock and b.lock name one file, a.lock is locked and
// b.lock dropped as its alias, and replacing only a.lock before acquisition makes the lock hold
// the new file while b.lock still names the old one. The function must not run, every lock is
// released, and the error names both the alias and the representative. It is not parallel
// because it sets the package-level lock test hook.
func TestFSLockRejectsRepresentativeChangedDuringAcquire(t *testing.T) {
	dir := lockDir(t)
	kept, alias := filepath.Join(dir, "a.lock"), filepath.Join(dir, "b.lock")
	require.NoError(t, os.WriteFile(kept, nil, 0o600))
	if err := os.Link(kept, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	lockBeforeAcquireHook = func() {
		require.NoError(t, os.Remove(kept))
		require.NoError(t, os.WriteFile(kept, nil, 0o600))
	}
	t.Cleanup(func() { lockBeforeAcquireHook = nil })

	_, err := runLockScript(t.Context(), dir, `fs.lock(["b.lock", "a.lock"], lambda: fail("must not run"))`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
	assert.Contains(t, err.Error(), filepath.Base(alias))
	assert.Contains(t, err.Error(), filepath.Base(kept))
	assert.NotContains(t, err.Error(), "must not run")
	requireLockFree(t, kept)
	requireLockFree(t, alias)
}

// TestFSLockCreatesLockFilesAndRejectsNonRegular verifies that every lock file exists before
// acquisition starts, created with owner-only permissions, and that a path naming a directory
// is refused.
func TestFSLockCreatesLockFilesAndRejectsNonRegular(t *testing.T) {
	t.Parallel()
	dir := lockDir(t)
	plan, err := planLockFiles(dir, []string{filepath.Join(dir, "one.lock"), filepath.Join(dir, "two.lock")})
	require.NoError(t, err)
	require.Len(t, plan.paths, 2)
	for _, name := range []string{"one.lock", "two.lock"} {
		assert.FileExists(t, filepath.Join(dir, name))
	}

	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	_, err = runLockScript(t.Context(), dir, `fs.lock("sub", lambda: 1)`, nil)
	require.ErrorIs(t, err, errUtils.ErrFileLockFailed)
	assert.ErrorIs(t, err, filelock.ErrNonRegularLockFile)
}

func TestFSLockProcessDiagnostic(t *testing.T) {
	t.Parallel()
	const record = "p123\ncatmos\nu501\nLerik\nf3\nl"
	assert.Equal(t, "Lock held by atmos (PID 123, user erik).", describeLockProcess([]byte(record+"W\n")))
	assert.Equal(t, "File open by atmos (PID 123, user erik).", describeLockProcess([]byte(record+" \n")))
	assert.Equal(t, "Lock held by atmos (PID 123, UID 501).", describeLockProcess([]byte("p123\ncatmos\nu501\nf3\nlR\n")))
	for _, invalid := range []string{"", record, record + "W\n" + record + " \n", "p123\ncatmos --secret\nu501\nf3\nlW\n"} {
		assert.Empty(t, describeLockProcess([]byte(invalid)))
	}
}

type lockProgressRecorder struct{ events []string }

func (r *lockProgressRecorder) Start() { r.events = append(r.events, "start") }
func (r *lockProgressRecorder) Stop()  { r.events = append(r.events, "stop") }

func TestFSLockInteractiveProgress(t *testing.T) {
	dir := lockDir(t)
	path := filepath.Join(dir, "wait.lock")
	opts := &lockArguments{dir: dir, paths: []string{path}, wait: true}
	progress := &lockProgressRecorder{}
	release, err := acquireWithProgress(t.Context(), opts, progress)
	require.NoError(t, err)
	defer release()
	assert.Equal(t, []string{"start", "stop"}, progress.events)
}

func TestFSLockCancelledProgress(t *testing.T) {
	dir := lockDir(t)
	path := filepath.Join(dir, "wait.lock")
	defer holdLock(t, path)()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	progress := &lockProgressRecorder{}
	_, err := acquireWithProgress(ctx, &lockArguments{dir: dir, paths: []string{path}, wait: true}, progress)
	require.Error(t, err)
	assert.Equal(t, []string{"start", "stop"}, progress.events)
}

func TestFSLockWaitCapturedOutput(t *testing.T) {
	var buf bytes.Buffer
	result, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: lockDir(t), Source: `output = fs.lock("quiet.lock", lambda: "ready", wait=True)`, Stderr: &buf, Stdout: &buf})
	require.NoError(t, err)
	assert.Equal(t, "ready", result.Value)
	assert.Empty(t, buf.String())
}
