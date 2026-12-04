package filelock

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTryExclusiveIsNonBlockingAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "try.lock")

	release, acquired, err := New(path).TryExclusive()
	require.NoError(t, err)
	require.True(t, acquired)

	start := time.Now()
	_, second, err := New(path).TryExclusive()
	require.NoError(t, err)
	require.False(t, second, "a held lock must not be acquired again")
	require.Less(t, time.Since(start), time.Second, "TryExclusive must not block")

	release()
	release() // Release is idempotent.

	release, acquired, err = New(path).TryExclusive()
	require.NoError(t, err)
	require.True(t, acquired, "the lock must be free after release")
	release()
}

func TestTryExclusiveFailsOnUnopenablePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dir", "try.lock")

	_, acquired, err := New(path).TryExclusive()
	require.ErrorIs(t, err, ErrAcquire)
	require.False(t, acquired)

	// A failed attempt must not leave the in-process coordinator held.
	_, err = New(path).Exclusive(context.Background())
	require.ErrorIs(t, err, ErrAcquire)
}

func TestTryExclusiveDoesNotJumpWaitingAcquirers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.lock")
	release, err := New(path).Exclusive(context.Background())
	require.NoError(t, err)

	got := make(chan func(), 1)
	go func() {
		rel, waitErr := New(path).Exclusive(context.Background())
		if waitErr == nil {
			got <- rel
		}
	}()
	time.Sleep(50 * time.Millisecond)
	release()

	select {
	case rel := <-got:
		_, acquired, tryErr := New(path).TryExclusive()
		require.NoError(t, tryErr)
		require.False(t, acquired)
		rel()
	case <-time.After(crossProcessLockTimeout):
		t.Fatal("waiting acquirer never got the lock")
	}
}

func TestExclusiveBlocksUntilReleasedAndHonorsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blocking.lock")
	release, err := New(path).Exclusive(context.Background())
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = New(path).Exclusive(ctx)
	require.ErrorIs(t, err, ErrAcquire)

	done := make(chan func(), 1)
	go func() {
		rel, waitErr := New(path).Exclusive(context.Background())
		if waitErr == nil {
			done <- rel
		}
	}()
	release()
	select {
	case rel := <-done:
		rel()
	case <-time.After(crossProcessLockTimeout):
		t.Fatal("blocked acquirer was not woken by release")
	}
}

func TestTryExclusiveConflictsWithSharedHolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.lock")
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- New(path).WithShared(context.Background(), func() error {
			close(held)
			<-release
			return nil
		})
	}()
	requireLockSignal(t, held, done, "shared lock was not acquired")

	_, acquired, err := New(path).TryExclusive()
	require.NoError(t, err)
	require.False(t, acquired)
	close(release)
	requireLockComplete(t, done)
}
