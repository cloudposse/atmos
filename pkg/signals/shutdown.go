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
