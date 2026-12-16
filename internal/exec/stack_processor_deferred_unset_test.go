package exec

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestDeferredUnsetStaysRemovedAfterResolution verifies that an !unset above an inherited function leaves the
// key absent after the deferred values resolve, and that a nested !unset removes its key from the function's
// map result instead of writing a marker back.
func TestDeferredUnsetStaysRemovedAfterResolution(t *testing.T) {
	t.Setenv("ATMOS_DEFERRED_UNSET_TEST", "inherited")
	config := bindingTestConfig(t, `name: prod
vars:
  scalar: !env ATMOS_DEFERRED_UNSET_TEST
  nested: !template '{"a": 1, "b": 2}'
components:
  terraform:
    app:
      vars:
        scalar: !unset ''
        nested: {b: !unset ''}
        kept: null
`)
	info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.NoError(t, err)
	require.NotContains(t, info.ComponentVarsSection, "scalar")
	require.Equal(t, map[string]any{"a": float64(1)}, info.ComponentVarsSection["nested"])
	require.Contains(t, info.ComponentVarsSection, "kept")
	require.True(t, UnsetMarker{IsUnset: true}.RemovesKey())
	require.False(t, UnsetMarker{}.RemovesKey())
}
