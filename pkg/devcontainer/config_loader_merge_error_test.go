package devcontainer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestMergeSpecMaps_MergeFailureReturnsInvalidConfigError pins the error contract of the
// spec list merge: a failure of the underlying merge is reported as an invalid devcontainer
// configuration and keeps its cause in the error chain.
// The inputs use a map[any]any value whose keys 1 and "1" become the same string key,
// which the merge rejects. YAML loaded through the Atmos configuration yields map[string]any,
// so this shape is only reachable from Go callers; it is used here to trigger the failure.
func TestMergeSpecMaps_MergeFailureReturnsInvalidConfigError(t *testing.T) {
	collidingKeys := func() map[any]any {
		return map[any]any{1: "x", "1": "y"}
	}

	tests := []struct {
		name string
		maps []map[string]any
	}{
		{
			name: "single item",
			maps: []map[string]any{
				{"containerEnv": collidingKeys()},
			},
		},
		{
			name: "first of two items",
			maps: []map[string]any{
				{"containerEnv": collidingKeys()},
				{"image": "alpine:latest"},
			},
		},
		{
			name: "last of two items",
			maps: []map[string]any{
				{"image": "alpine:latest"},
				{"containerEnv": collidingKeys()},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := mergeSpecMaps(tt.maps, "test")

			require.Error(t, err)
			require.ErrorIs(t, err, errUtils.ErrInvalidDevcontainerConfig)
			require.ErrorIs(t, err, errUtils.ErrMerge)
			require.ErrorIs(t, err, errUtils.ErrMergeKeyCollision)
			assert.Nil(t, result)
		})
	}
}
