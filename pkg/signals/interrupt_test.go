package signals

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSuspendInterruptExit_SuspendAndRelease(t *testing.T) {
	assert.False(t, InterruptExitSuspended())

	release := SuspendInterruptExit()
	assert.True(t, InterruptExitSuspended())

	release()
	assert.False(t, InterruptExitSuspended())
}

func TestSuspendInterruptExit_Nesting(t *testing.T) {
	releaseOuter := SuspendInterruptExit()
	releaseInner := SuspendInterruptExit()
	assert.True(t, InterruptExitSuspended())

	releaseInner()
	assert.True(t, InterruptExitSuspended(), "outer suspension must still be active")

	releaseOuter()
	assert.False(t, InterruptExitSuspended())
}

func TestSuspendInterruptExit_ReleaseIsIdempotent(t *testing.T) {
	release := SuspendInterruptExit()
	release()
	release()
	release()
	assert.False(t, InterruptExitSuspended(), "double release must not underflow the counter")

	// A new suspension still works after redundant releases.
	release2 := SuspendInterruptExit()
	assert.True(t, InterruptExitSuspended())
	release2()
	assert.False(t, InterruptExitSuspended())
}

func TestSuspendInterruptExit_Concurrent(t *testing.T) {
	const goroutines = 50

	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := SuspendInterruptExit()
			assert.True(t, InterruptExitSuspended())
			release()
		}()
	}
	wg.Wait()

	assert.False(t, InterruptExitSuspended())
}

func TestExitCleanups_RunInReverseOrder(t *testing.T) {
	var order []string
	d1 := RegisterExitCleanup(func() { order = append(order, "first") })
	d2 := RegisterExitCleanup(func() { order = append(order, "second") })
	defer d1()
	defer d2()

	RunExitCleanups()
	assert.Equal(t, []string{"second", "first"}, order, "cleanups must run most-recent-first, like defers")
}

func TestExitCleanups_FinalPhase(t *testing.T) {
	var order []string
	record := func(name string) func() { return func() { order = append(order, name) } }
	t.Cleanup(RegisterFinalExitCleanup(record("files1")))
	t.Cleanup(RegisterExitCleanup(record("child1")))
	t.Cleanup(RegisterFinalExitCleanup(record("files2")))
	t.Cleanup(RegisterExitCleanup(record("child2")))

	RunExitCleanups()
	assert.Equal(t, []string{"child2", "child1", "files2", "files1"}, order)
}

func TestExitCleanups_DeregisterRemovesAndIsIdempotent(t *testing.T) {
	ran := false
	deregister := RegisterExitCleanup(func() { ran = true })
	deregister()
	deregister()

	RunExitCleanups()
	assert.False(t, ran, "deregistered cleanups must not run")
}
