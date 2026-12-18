package signals

import (
	"context"
	"os"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetShutdownForTest(t *testing.T) {
	t.Helper()
	shutdownMu.Lock()
	old, oldDelivered := committedSignal, deliveredSignal
	oldRollbacks, oldCode := exitRollbacks, handoffCode
	exitRollbacks, handoffCode = nil, nil
	committedSignal, deliveredSignal = nil, nil
	shutdownMu.Unlock()
	t.Cleanup(func() {
		shutdownMu.Lock()
		defer shutdownMu.Unlock()
		assert.Empty(t, shutdownOwners, "operations must release shutdown ownership")
		committedSignal, deliveredSignal = old, oldDelivered
		exitRollbacks, handoffCode = oldRollbacks, oldCode
	})
}

func TestShutdownExitHandoff(t *testing.T) {
	for _, outcome := range []string{"success first", "signal first", "command failure"} {
		t.Run(outcome, func(t *testing.T) {
			resetShutdownForTest(t)
			removed := 0
			OnExitFailure(func() { removed++ })
			switch outcome {
			case "success first":
				require.Equal(t, 0, CommitExitCode(0))
				require.False(t, HandleShutdownSignal(syscall.SIGTERM))
				assert.Equal(t, 0, CommitExitCode(143))
				assert.Zero(t, removed)
			case "signal first":
				require.False(t, HandleShutdownSignal(syscall.SIGTERM))
				require.Equal(t, 143, CommitExitCode(0))
				assert.Equal(t, 143, CommitExitCode(143))
				assert.Equal(t, 1, removed)
			case "command failure":
				assert.Equal(t, 1, CommitExitCode(1))
				assert.Equal(t, 1, removed)
			}
		})
	}
}

func TestShutdownCancelsAllOwnersWithOriginalSignal(t *testing.T) {
	resetShutdownForTest(t)
	first, releaseFirst := WithShutdownContext(context.Background())
	defer releaseFirst()
	second, releaseSecond := WithShutdownContext(context.Background())
	defer releaseSecond()

	require.True(t, HandleShutdownSignal(os.Interrupt))
	require.ErrorIs(t, first.Err(), context.Canceled)
	require.ErrorIs(t, second.Err(), context.Canceled)
	assert.Equal(t, os.Interrupt, CancellationSignal(first))
	require.False(t, HandleShutdownSignal(syscall.SIGTERM), "a repeated signal forces the exit")
	assert.Equal(t, os.Interrupt, CancellationSignal(second), "the first signal determines shutdown")
}

// TestShutdownRepeatedSignalResetsAfterOwnersRelease verifies that the forced-exit rule
// applies only while the owners canceled by the first signal are still active.
func TestShutdownRepeatedSignalResetsAfterOwnersRelease(t *testing.T) {
	resetShutdownForTest(t)
	_, releaseFirst := WithShutdownContext(context.Background())
	require.True(t, HandleShutdownSignal(syscall.SIGTERM))
	releaseFirst()

	ctx, releaseSecond := WithShutdownContext(context.Background())
	defer releaseSecond()

	require.True(t, HandleShutdownSignal(os.Interrupt), "a new owner gets its own graceful shutdown")
	assert.Equal(t, os.Interrupt, CancellationSignal(ctx))
}

func TestShutdownReleaseDoesNotRemoveSuccessor(t *testing.T) {
	resetShutdownForTest(t)
	_, releaseFirst := WithShutdownContext(context.Background())
	releaseFirst()
	ctx, releaseSecond := WithShutdownContext(context.Background())
	defer releaseSecond()
	releaseFirst()

	require.True(t, HandleShutdownSignal(syscall.SIGTERM))
	assert.Equal(t, syscall.SIGTERM, CancellationSignal(ctx))
}

func TestShutdownCommittedBeforeRegistration(t *testing.T) {
	resetShutdownForTest(t)
	require.False(t, HandleShutdownSignal(syscall.SIGTERM))

	ctx, release := WithShutdownContext(context.Background())
	defer release()

	require.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.Equal(t, syscall.SIGTERM, CancellationSignal(ctx))
}

// TestShutdownRegistrationRace verifies that concurrent registration and signal handling always cancel the
// operation with the original signal.
func TestShutdownRegistrationRace(t *testing.T) {
	for range 20 {
		t.Run("registration races signal", func(t *testing.T) {
			resetShutdownForTest(t)
			start := make(chan struct{})
			var ctx context.Context
			var release func()
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				ctx, release = WithShutdownContext(context.Background())
			}()
			go func() {
				defer wg.Done()
				<-start
				HandleShutdownSignal(os.Interrupt)
			}()
			close(start)
			wg.Wait()
			defer release()

			require.ErrorIs(t, ctx.Err(), context.Canceled)
			assert.Equal(t, os.Interrupt, CancellationSignal(ctx))
		})
	}
}

func TestShutdownCauseAndExitCodes(t *testing.T) {
	resetShutdownForTest(t)
	ctx, release := WithShutdownContext(context.Background())
	assert.Nil(t, CancellationSignal(ctx))
	release()
	assert.Nil(t, CancellationSignal(ctx), "normal release is not a shutdown signal")
	assert.Equal(t, 130, ExitCodeForSignal(os.Interrupt))
	assert.Equal(t, 143, ExitCodeForSignal(syscall.SIGTERM))
	assert.Equal(t, 130, ExitCodeForSignal(nil))
}

// TestShutdownCancelsOwnerRegisteredDuringShutdown verifies that an operation started
// after the first signal is canceled immediately rather than outliving a forced exit.
func TestShutdownCancelsOwnerRegisteredDuringShutdown(t *testing.T) {
	resetShutdownForTest(t)
	_, releaseFirst := WithShutdownContext(context.Background())
	defer releaseFirst()
	require.True(t, HandleShutdownSignal(syscall.SIGTERM))

	ctx, releaseLate := WithShutdownContext(context.Background())
	defer releaseLate()

	require.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.Equal(t, syscall.SIGTERM, CancellationSignal(ctx))
}
