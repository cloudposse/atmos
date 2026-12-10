package output

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

var cacheRef = ComponentRef{Component: "app-image", Stack: "prod"}

func countingLoad(calls *atomic.Int32, version string) LoadFunc {
	return func(context.Context) (Set, error) {
		calls.Add(1)
		time.Sleep(10 * time.Millisecond) // Let parallel readers pile up on one lookup.
		return Set{Component: cacheRef.Component, Stack: cacheRef.Stack, Values: map[string]Value{"image": {Value: version}}}, nil
	}
}

// 50 readers of one source make one lookup and all see the same value (SC-010).
func TestCache_OneLookupForParallelReaders(t *testing.T) {
	c := NewCache()
	var calls atomic.Int32
	load := countingLoad(&calls, "v1")

	const readers = 50
	values := make([]any, readers)
	var wg sync.WaitGroup
	for i := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set, err := c.Get(context.Background(), cacheRef, load)
			assert.NoError(t, err)
			values[i], _ = set.Get("image")
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, "v1", values[0])
	assert.Equal(t, "v1", values[readers-1])
}

func TestCache_FailureIsRememberedWithoutASecondCall(t *testing.T) {
	c := NewCache()
	var calls atomic.Int32
	boom := errors.New("registry unreachable")
	load := func(context.Context) (Set, error) { calls.Add(1); return Set{}, boom }

	for range 3 {
		_, err := c.Get(context.Background(), cacheRef, load)
		require.ErrorIs(t, err, boom)
	}
	assert.Equal(t, int32(1), calls.Load())
}

func TestCache_InvalidateForcesANewLookup(t *testing.T) {
	c := NewCache()
	var calls atomic.Int32

	first, err := c.Get(context.Background(), cacheRef, countingLoad(&calls, "v1"))
	require.NoError(t, err)
	c.Invalidate(cacheRef)
	second, err := c.Get(context.Background(), cacheRef, countingLoad(&calls, "v2"))
	require.NoError(t, err)

	v1, _ := first.Get("image")
	v2, _ := second.Get("image")
	assert.Equal(t, "v1", v1)
	assert.Equal(t, "v2", v2)
	assert.Equal(t, int32(2), calls.Load())
}

// Negative path: without Invalidate the old value is reused.
func TestCache_WithoutInvalidateTheOldValueIsReused(t *testing.T) {
	c := NewCache()
	var calls atomic.Int32
	_, err := c.Get(context.Background(), cacheRef, countingLoad(&calls, "v1"))
	require.NoError(t, err)
	got, err := c.Get(context.Background(), cacheRef, countingLoad(&calls, "v2"))
	require.NoError(t, err)

	v, _ := got.Get("image")
	assert.Equal(t, "v1", v)
	assert.Equal(t, int32(1), calls.Load())
}

// Nothing is kept between commands: a new cache object starts empty.
func TestCache_NothingKeptBetweenCommands(t *testing.T) {
	var calls atomic.Int32
	for range 2 {
		_, err := NewCache().Get(context.Background(), cacheRef, countingLoad(&calls, "v1"))
		require.NoError(t, err)
	}
	assert.Equal(t, int32(2), calls.Load())
}

func TestCache_DifferentComponentsAreIndependent(t *testing.T) {
	c := NewCache()
	var calls atomic.Int32
	other := ComponentRef{Component: "other", Stack: "prod"}
	_, err := c.Get(context.Background(), cacheRef, countingLoad(&calls, "v1"))
	require.NoError(t, err)
	_, err = c.Get(context.Background(), other, countingLoad(&calls, "v1"))
	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
}

// A lookup that does not answer in time fails with the timeout error and is not retried.
func TestCache_LookupTimeout(t *testing.T) {
	c := NewCache(WithTimeout(20 * time.Millisecond))
	var calls atomic.Int32
	load := func(ctx context.Context) (Set, error) {
		calls.Add(1)
		<-ctx.Done()
		return Set{}, ctx.Err()
	}

	_, err := c.Get(context.Background(), cacheRef, load)
	require.ErrorIs(t, err, errUtils.ErrOutputLookupTimeout)
	assert.Contains(t, err.Error(), cacheRef.String())

	_, err = c.Get(context.Background(), cacheRef, load)
	require.ErrorIs(t, err, errUtils.ErrOutputLookupTimeout)
	assert.Equal(t, int32(1), calls.Load(), "a timed-out lookup is not retried")
}

func TestCache_DefaultTimeoutIs30Seconds(t *testing.T) {
	assert.Equal(t, 30*time.Second, NewCache().timeout)
}

// A waiting reader stops when its own context is done.
func TestCache_WaiterHonorsItsContext(t *testing.T) {
	c := NewCache()
	release := make(chan struct{})
	started := make(chan struct{})
	go func() {
		_, _ = c.Get(context.Background(), cacheRef, func(context.Context) (Set, error) {
			close(started)
			<-release
			return Set{}, nil
		})
	}()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Get(ctx, cacheRef, nil)
	require.ErrorIs(t, err, context.Canceled)
	close(release)
}
