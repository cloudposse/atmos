package filelock

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLockRejectsNonRegularLockPath verifies that a directory at the lock path fails with
// ErrAcquire instead of being opened and locked, and that the in-process entry is released.
func TestLockRejectsNonRegularLockPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	require.NoError(t, os.Mkdir(path, 0o700))
	lock := New(path)

	release, acquired, err := lock.TryExclusive()
	require.ErrorIs(t, err, ErrAcquire)
	assert.ErrorIs(t, err, ErrNonRegularLockFile)
	assert.False(t, acquired)
	assert.Nil(t, release)

	for _, shared := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		release, err := lock.acquire(ctx, shared)
		cancel()
		require.ErrorIs(t, err, ErrAcquire)
		assert.ErrorIs(t, err, ErrNonRegularLockFile)
		assert.Nil(t, release)
	}

	// The in-process entry must not stay held after the rejection.
	releaseProcess, ok := tryProcessLock(path)
	require.True(t, ok)
	releaseProcess()
}

// TestLockCreatesAbsentLockFile verifies that an absent lock path still creates a regular file.
func TestLockCreatesAbsentLockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	release, acquired, err := New(path).TryExclusive()
	require.NoError(t, err)
	require.True(t, acquired)
	release()

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, info.Mode().IsRegular())
}
