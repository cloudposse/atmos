package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"
)

// TestLockFollowsTheFileThePathNames verifies that a lock taken on a file the path no longer
// names is released and retried, so the callback never runs under the lock of a replaced or
// deleted lock file. The first lock is forced onto the old file and the path is changed
// before the identity check, reproducing the window between open and lock.
func TestLockFollowsTheFileThePathNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow replacing or deleting a locked file")
	}
	for _, test := range []struct {
		name   string
		change func(t *testing.T, path string)
	}{
		{name: "replaced", change: func(t *testing.T, path string) {
			t.Helper()
			require.NoError(t, os.WriteFile(path+".next", nil, 0o600))
			require.NoError(t, os.Rename(path+".next", path))
		}},
		{name: "deleted", change: func(t *testing.T, path string) {
			t.Helper()
			require.NoError(t, os.Remove(path))
		}},
	} {
		for _, shared := range []bool{false, true} {
			mode := "exclusive"
			if shared {
				mode = "shared"
			}
			t.Run(test.name+"/"+mode, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "state.lock")
				opens := 0
				var stale *flock.Flock
				original := newFlock
				t.Cleanup(func() { newFlock = original })
				newFlock = func(p string, opts ...flock.Option) *flock.Flock {
					opens++
					fl := original(p, opts...)
					if opens == 1 {
						// Lock the current file, then change the path before the identity check.
						locked, err := fl.TryLock()
						require.NoError(t, err)
						require.True(t, locked)
						test.change(t, p)
						stale = fl
					}
					return fl
				}

				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				lock := New(path)
				run := lock.WithExclusive
				if shared {
					run = lock.WithShared
				}
				require.NoError(t, run(ctx, func() error {
					_, err := os.Stat(path)
					require.NoError(t, err, "the callback runs with a lock file at the path")
					require.False(t, stale.Locked() || stale.RLocked(), "the stale lock was released")
					return nil
				}))
				require.Equal(t, 2, opens, "the stale lock is retried on the file the path names")
			})
		}
	}
}

// TestLockFailsWhenTheHeldFileCannotBeInspected verifies that a lock whose held file cannot be
// described is released and reported as an acquisition failure, never handed to the callback.
func TestLockFailsWhenTheHeldFileCannotBeInspected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	original := statHeld
	t.Cleanup(func() { statHeld = original })
	inspectErr := errors.New("descriptor cannot be inspected")
	statHeld = func(*flock.Flock) (os.FileInfo, error) { return nil, inspectErr }

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := New(path).WithExclusive(ctx, func() error {
		t.Fatal("the callback must not run without a confirmed lock")
		return nil
	})
	require.ErrorIs(t, err, ErrAcquire)
	require.ErrorIs(t, err, inspectErr)

	other := flock.New(path)
	locked, lockErr := other.TryLock()
	require.NoError(t, lockErr)
	require.True(t, locked, "the unconfirmed lock was released")
	require.NoError(t, other.Unlock())
}

func TestLockReturnsPathInspectionError(t *testing.T) {
	held := flock.New(filepath.Join(t.TempDir(), "held.lock"))
	original := newFlock
	t.Cleanup(func() { newFlock = original })
	newFlock = func(string, ...flock.Option) *flock.Flock { return held }

	// Supply a valid descriptor but a pathname that Stat cannot inspect on any OS.
	const path = "invalid\x00path"
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := New(path).WithExclusive(ctx, func() error {
		t.Fatal("callback ran after pathname inspection failed")
		return nil
	})
	require.ErrorIs(t, err, ErrAcquire)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, path, pathErr.Path)
	require.False(t, held.Locked())
}

// Swap the middle lock after its path check, before flock opens it.
func TestPlanChecksHeldDescriptorBeforeNextLock(t *testing.T) {
	for _, wait := range []bool{false, true} {
		name := "try"
		if wait {
			name = "wait"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			plan, err := Prepare(dir, []string{filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")})
			require.NoError(t, err)
			original := newFlock
			t.Cleanup(func() { newFlock = original })
			var opened []string
			newFlock = func(path string, opts ...flock.Option) *flock.Flock {
				opened = append(opened, path)
				if path == plan.paths[1] {
					require.NoError(t, os.Rename(path, path+".old"))
					require.NoError(t, os.WriteFile(path, nil, 0o600))
				}
				return original(path, opts...)
			}
			release, err := plan.Acquire(t.Context(), wait, time.Second)
			newFlock = original
			if release != nil {
				release()
			}
			require.ErrorContains(t, err, "prepare the lock plan again")
			require.Equal(t, plan.paths[:2], opened)
			for _, path := range plan.paths[:2] {
				unlock, ok, lockErr := New(path).TryExclusive()
				require.NoError(t, lockErr)
				require.True(t, ok)
				unlock()
			}
		})
	}
}
