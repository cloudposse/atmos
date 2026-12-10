package output

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// realSystem stands for the cloud, the cluster or the registry that a reader asks. A failed run
// changes nothing in it, so a read after a failed run sees what the last good run left (FR-006).
type realSystem struct {
	image  string
	exists bool
}

func (s *realSystem) run(succeeds bool, image string) {
	if succeeds {
		s.image, s.exists = image, true
	}
}

func (s *realSystem) load(context.Context) (Set, error) {
	if !s.exists {
		return Set{}, fmt.Errorf("%w: component %q in stack %q", errUtils.ErrOutputNotFound, cacheRef.Component, cacheRef.Stack)
	}
	return Set{
		Component: cacheRef.Component,
		Stack:     cacheRef.Stack,
		Values:    map[string]Value{"image": {Value: s.image, Kind: KeyIdentifying}, "digest": {Value: "sha256:" + s.image, Kind: KeyIdentifying}},
	}, nil
}

func TestFailedRun_ReadReturnsWhatTheSystemHoldsNow(t *testing.T) {
	system := &realSystem{}
	system.run(true, "app:1")
	system.run(false, "app:2") // The last run failed.

	set, err := NewCache().Get(context.Background(), cacheRef, system.load)

	require.NoError(t, err)
	image, err := set.Get("image")
	require.NoError(t, err)
	assert.Equal(t, "app:1", image, "the earlier output, not the failed run")
	assert.Equal(t, []string{"digest", "image"}, set.Keys(), "the whole earlier set, never a partial one")
}

func TestFailedRun_NoOutputAtAllIsNotFound(t *testing.T) {
	system := &realSystem{}
	system.run(false, "app:1") // The first run failed, so nothing exists.

	_, err := NewCache().Get(context.Background(), cacheRef, system.load)

	require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
	assert.Contains(t, err.Error(), cacheRef.Component)
	assert.Contains(t, err.Error(), cacheRef.Stack)
}

// A successful run is not affected: the read sees the new output.
func TestFailedRun_SuccessfulRunIsNotAffected(t *testing.T) {
	system := &realSystem{}
	system.run(true, "app:1")
	system.run(true, "app:2")

	set, err := NewCache().Get(context.Background(), cacheRef, system.load)

	require.NoError(t, err)
	image, _ := set.Get("image")
	assert.Equal(t, "app:2", image)
}

// A read that failed is remembered for the command; a source that runs afterwards is read again.
func TestFailedRun_RunningTheSourceDropsTheRememberedFailure(t *testing.T) {
	system := &realSystem{}
	cache := NewCache()
	_, err := cache.Get(context.Background(), cacheRef, system.load)
	require.ErrorIs(t, err, errUtils.ErrOutputNotFound)

	system.run(true, "app:3")
	cache.Invalidate(cacheRef)
	set, err := cache.Get(context.Background(), cacheRef, system.load)

	require.NoError(t, err)
	image, _ := set.Get("image")
	assert.Equal(t, "app:3", image)
}
