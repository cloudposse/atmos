//go:build windows

package cache

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestWindowsFileLockExecutesCallbacksWithoutNativeLocking(t *testing.T) {
	lock := NewFileLock("unused-cache-path")

	_, ok := lock.(*noopFileLock)
	require.True(t, ok)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	methods := []struct {
		name string
		run  func(func() error) error
	}{
		{name: "exclusive", run: lock.WithLock},
		{name: "context", run: func(fn func() error) error { return lock.WithLockContext(ctx, fn) }},
		{name: "shared", run: lock.WithRLock},
	}

	for _, tt := range methods {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			err := tt.run(func() error {
				called = true
				return nil
			})
			require.NoError(t, err)
			require.True(t, called)

			want := errors.New("callback error")
			require.ErrorIs(t, tt.run(func() error { return want }), want)
		})
	}
}

func TestTryWithRLockWindowsExecutesCallback(t *testing.T) {
	executed := false
	acquired, err := NewFileLockAtPath("C:/tmp/repositories.lock").TryWithRLock(func() error {
		executed = true
		return nil
	})
	require.NoError(t, err)
	require.True(t, acquired)
	require.True(t, executed)
}

func TestTryWithRLockWindowsPropagatesCallbackError(t *testing.T) {
	want := errors.New("callback error")

	acquired, err := NewFileLockAtPath("C:/tmp/repositories.lock").TryWithRLock(func() error {
		return want
	})

	require.ErrorIs(t, err, want)
	require.True(t, acquired, "Windows locking is a no-op, so acquired is always true")
}

func TestNewNativeFileLockExcludesOtherHoldersOnWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.yaml")
	held := flock.New(path + ".lock")
	locked, err := held.TryLock()
	require.NoError(t, err)
	require.True(t, locked)
	t.Cleanup(func() { _ = held.Unlock() })

	lock := NewNativeFileLock(path)
	err = lock.WithLock(func() error {
		t.Error("callback must not run while the lock is held")
		return nil
	})
	require.ErrorIs(t, err, errUtils.ErrCacheLocked)

	require.NoError(t, held.Unlock())
	called := false
	require.NoError(t, lock.WithLock(func() error {
		called = true
		return nil
	}))
	require.True(t, called)
}
