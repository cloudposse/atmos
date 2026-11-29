//go:build !windows

package filelock

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLockDoesNotBlockOnFIFO verifies that a FIFO with no writer at the lock path is rejected
// right away. Opening it for reading would otherwise block forever while the in-process entry
// stays held.
func TestLockDoesNotBlockOnFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	lock := New(path)

	done := make(chan error, 2)
	go func() {
		_, _, err := lock.TryExclusive()
		done <- err
	}()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err := lock.Exclusive(ctx)
		done <- err
	}()
	for range 2 {
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrAcquire)
			assert.ErrorIs(t, err, ErrNonRegularLockFile)
		case <-time.After(5 * time.Second):
			t.Fatal("locking a FIFO lock path blocked")
		}
	}
}
