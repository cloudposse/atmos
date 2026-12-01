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

	// The two attempts run one after the other: run together, one would see the other's
	// in-process entry and report contention instead of reaching the lock path.
	attempts := map[string]func() error{
		"TryExclusive": func() error {
			_, _, err := lock.TryExclusive()
			return err
		},
		"Exclusive": func() error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_, err := lock.Exclusive(ctx)
			return err
		},
	}
	for _, name := range []string{"TryExclusive", "Exclusive"} {
		done := make(chan error, 1)
		go func() { done <- attempts[name]() }()
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrAcquire, name)
			assert.ErrorIs(t, err, ErrNonRegularLockFile, name)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s blocked on a FIFO lock path", name)
		}
	}
}
