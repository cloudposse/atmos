package signals

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"

	"github.com/cloudposse/atmos/pkg/perf"
)

var (
	shutdownMu      sync.Mutex
	shutdownSeq     int
	shutdownOwners  = map[int]context.CancelCauseFunc{}
	committedSignal os.Signal
	// The deliveredSignal value records that the active owners were already canceled. It is
	// cleared when the last owner releases, so later operations get their own graceful shutdown.
	deliveredSignal os.Signal
	// Protected by shutdownMu so a pending handoff and a hard exit agree on the result.
	exitRollbacks []func()
	handoffCode   *int
)

type shutdownCause struct{ signal os.Signal }

func (c shutdownCause) Error() string {
	defer perf.Track(nil, "signals.shutdownCause.Error")()

	return "interrupted by " + c.signal.String()
}

// WithShutdownContext gives an operation ownership of graceful signal shutdown.
// Release it only after its children have stopped and its resources are cleaned up.
// A signal already committed to hard exit, or already delivered to active owners,
// cancels new operations before they start.
func WithShutdownContext(parent context.Context) (context.Context, func()) {
	defer perf.Track(nil, "signals.WithShutdownContext")()

	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancelCause(parent)
	shutdownMu.Lock()
	shutdownSeq++
	id := shutdownSeq
	// An operation started while earlier owners are already shutting down stops at once,
	// so a repeated signal that forces the exit cannot skip its graceful cancellation.
	if pending := pendingShutdownSignal(); pending != nil {
		cancel(shutdownCause{signal: pending})
	} else {
		shutdownOwners[id] = cancel
	}
	shutdownMu.Unlock()

	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			shutdownMu.Lock()
			delete(shutdownOwners, id)
			if len(shutdownOwners) == 0 {
				deliveredSignal = nil
			}
			shutdownMu.Unlock()
			cancel(nil)
		})
	}
}

// pendingShutdownSignal returns the signal that new operations must observe. The caller holds shutdownMu.
func pendingShutdownSignal() os.Signal {
	if committedSignal != nil {
		return committedSignal
	}
	return deliveredSignal
}

// HandleShutdownSignal cancels active owners and lets their normal return paths
// perform cleanup and preserve exit codes. False commits the caller to hard exit.
// A repeated signal while owners are still active forces the exit, so an owner
// blocked on work that ignores its context cannot veto shutdown indefinitely.
func HandleShutdownSignal(sig os.Signal) bool {
	defer perf.Track(nil, "signals.HandleShutdownSignal")()

	shutdownMu.Lock()
	defer shutdownMu.Unlock()
	if len(shutdownOwners) == 0 || deliveredSignal != nil {
		committedSignal = sig
		return false
	}
	deliveredSignal = sig
	for _, cancel := range shutdownOwners {
		cancel(shutdownCause{signal: sig})
	}
	return true
}

// OnExitFailure retains a rollback until the CLI commits its actual exit status.
// Register it before releasing the shutdown owner that prepared the handoff.
func OnExitFailure(rollback func()) {
	defer perf.Track(nil, "signals.OnExitFailure")()

	shutdownMu.Lock()
	defer shutdownMu.Unlock()
	exitRollbacks = append(exitRollbacks, sync.OnceFunc(rollback))
}

// CommitExitCode arbitrates competing normal and signal exits only for pending
// handoffs. Both callers must finish the same rollback before either can exit.
func CommitExitCode(code int) int {
	defer perf.Track(nil, "signals.CommitExitCode")()

	shutdownMu.Lock()
	rollbacks := exitRollbacks
	if len(rollbacks) != 0 {
		if handoffCode == nil {
			// A hard exit can be committed just before RequestExit records its code.
			if committedSignal != nil && code == 0 {
				code = ExitCodeForSignal(committedSignal)
			}
			handoffCode = &code
		}
		code = *handoffCode
	}
	shutdownMu.Unlock()
	if code != 0 {
		for _, rollback := range rollbacks {
			rollback()
		}
	}
	return code
}

// CancellationSignal returns the shutdown signal that canceled ctx, if any.
func CancellationSignal(ctx context.Context) os.Signal {
	defer perf.Track(nil, "signals.CancellationSignal")()

	if ctx == nil {
		return nil
	}
	var cause shutdownCause
	if errors.As(context.Cause(ctx), &cause) {
		return cause.signal
	}
	return nil
}

// ExitCodeForSignal returns the conventional shell exit status for a signal.
func ExitCodeForSignal(sig os.Signal) int {
	defer perf.Track(nil, "signals.ExitCodeForSignal")()

	if value, ok := sig.(syscall.Signal); ok {
		return signalExitCodeBase + int(value)
	}
	return signalExitCodeBase + int(syscall.SIGINT)
}
