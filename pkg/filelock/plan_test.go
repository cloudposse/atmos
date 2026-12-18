package filelock

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hardLinkedLockFiles creates a.lock and z.lock as hard links to one file and b.lock as another,
// so sorting by path name orders the shared file first for one set and last for the other.
func hardLinkedLockFiles(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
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

func TestPlanPartialCleanup(t *testing.T) {
	dir := t.TempDir()
	plan, err := Prepare(dir, []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")})
	require.NoError(t, err)
	release, err := New(plan.paths[1]).Exclusive(t.Context())
	require.NoError(t, err)
	defer release()
	for _, wait := range []bool{false, true} {
		_, err = plan.Acquire(t.Context(), wait, 25*time.Millisecond)
		var held *HeldError
		require.ErrorAs(t, err, &held)
		free, ok, lockErr := New(plan.paths[0]).TryExclusive()
		require.NoError(t, lockErr)
		require.True(t, ok)
		free()
	}
}

func TestPlanRejectsReplacedLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan, err := Prepare(dir, []string{filepath.Join(dir, "a"), filepath.Join(dir, "b")})
	require.NoError(t, err)
	path := plan.paths[1]
	require.NoError(t, os.Rename(path, path+".original"))
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	for _, wait := range []bool{false, true} {
		release, acquireErr := plan.Acquire(t.Context(), wait, time.Second)
		if release != nil {
			release()
		}
		require.ErrorContains(t, acquireErr, "changed after lock preparation")
		free, ok, lockErr := New(plan.paths[0]).TryExclusive()
		require.NoError(t, lockErr)
		require.True(t, ok)
		free()
	}
}

func TestLockFailureRetainsPathError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "private.lock")
	cause := &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
	err := lockFailure(dir, path, cause)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, os.ErrPermission)
	assert.NotContains(t, err.Error(), dir)
}

func TestLockFailureThroughSymlinkedDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	for _, parent := range []string{link, resolved} {
		path := filepath.Join(parent, "private.lock")
		cause := &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		err := lockFailure(link, path, cause)
		require.ErrorIs(t, err, cause)
		assert.EqualError(t, err, "Cannot lock private.lock: "+os.ErrPermission.Error())
	}
}
