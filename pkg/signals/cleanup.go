package signals

import (
	"sort"
	"sync"

	"github.com/cloudposse/atmos/pkg/perf"
)

type exitCleanup struct {
	run   func()
	final bool
}

// exitCleanups holds cleanup functions that must run before the process exits
// through the signal handler. Because os.Exit skips deferred functions, state that
// must be undone on signal exit (e.g. terminal raw mode during a TTY session)
// is registered here and run by the main signal handler.
var (
	exitCleanupsMu sync.Mutex
	exitCleanups   = map[int]exitCleanup{}
	exitCleanupSeq int
)

// RegisterExitCleanup registers a cleanup to run if the process exits through
// the signal handler. The returned deregister function removes it (idempotent)
// and must be called when the cleanup has been performed normally.
func RegisterExitCleanup(cleanup func()) (deregister func()) {
	defer perf.Track(nil, "signals.RegisterExitCleanup")()

	return registerExitCleanup(cleanup, false)
}

// RegisterFinalExitCleanup schedules resource removal after ordinary exit
// cleanups, including cancellation and waiting for registered children.
func RegisterFinalExitCleanup(cleanup func()) func() {
	defer perf.Track(nil, "signals.RegisterFinalExitCleanup")()

	return registerExitCleanup(cleanup, true)
}

func registerExitCleanup(cleanup func(), final bool) func() {
	exitCleanupsMu.Lock()
	exitCleanupSeq++
	id := exitCleanupSeq
	exitCleanups[id] = exitCleanup{run: cleanup, final: final}
	exitCleanupsMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			exitCleanupsMu.Lock()
			delete(exitCleanups, id)
			exitCleanupsMu.Unlock()
		})
	}
}

// RunExitCleanups runs all registered exit cleanups (most recent first within each phase).
// Called by the main signal handler before exiting the process.
func RunExitCleanups() {
	defer perf.Track(nil, "signals.RunExitCleanups")()

	exitCleanupsMu.Lock()
	ids := make([]int, 0, len(exitCleanups))
	for id := range exitCleanups {
		ids = append(ids, id)
	}
	// Most recent first (higher id = registered later), like defers.
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if exitCleanups[a].final != exitCleanups[b].final {
			return !exitCleanups[a].final
		}
		return a > b
	})
	fns := make([]func(), 0, len(ids))
	for _, id := range ids {
		fns = append(fns, exitCleanups[id].run)
	}
	exitCleanupsMu.Unlock()

	for _, fn := range fns {
		fn()
	}
}
