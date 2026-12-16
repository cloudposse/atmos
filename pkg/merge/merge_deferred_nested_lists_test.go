package merge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// deferredValues wraps values as deferred values in precedence order.
func deferredValues(values ...any) []*DeferredValue {
	result := make([]*DeferredValue, len(values))
	for i, value := range values {
		result[i] = &DeferredValue{Value: value, Precedence: i}
	}
	return result
}

// TestMergeDeferredValues_NestedListsFollowTheStrategy verifies that the lists nested in deferred maps and in
// the items of deferred lists combine according to the list merge strategy, as the stack merge combines them.
func TestMergeDeferredValues_NestedListsFollowTheStrategy(t *testing.T) {
	tests := []struct {
		name     string
		strategy string
		values   []any
		want     any
	}{
		{
			name:     "append appends a list nested in a map",
			strategy: ListMergeStrategyAppend,
			values:   []any{map[string]any{"n": []any{"a"}}, map[string]any{"n": []any{"b"}}},
			want:     map[string]any{"n": []any{"a", "b"}},
		},
		{
			name:     "append appends a list nested deeper in a map",
			strategy: ListMergeStrategyAppend,
			values: []any{
				map[string]any{"outer": map[string]any{"n": []any{"a"}}},
				map[string]any{"outer": map[string]any{"n": []any{"b"}}},
			},
			want: map[string]any{"outer": map[string]any{"n": []any{"a", "b"}}},
		},
		{
			name:     "merge merges a list nested in a map by index",
			strategy: ListMergeStrategyMerge,
			values: []any{
				map[string]any{"n": []any{map[string]any{"x": 1}}},
				map[string]any{"n": []any{map[string]any{"y": 2}, map[string]any{"z": 3}}},
			},
			want: map[string]any{"n": []any{map[string]any{"x": 1, "y": 2}, map[string]any{"z": 3}}},
		},
		{
			name:     "replace replaces a list nested in a map",
			strategy: ListMergeStrategyReplace,
			values:   []any{map[string]any{"n": []any{"a"}, "k": 1}, map[string]any{"n": []any{"b"}}},
			want:     map[string]any{"n": []any{"b"}, "k": 1},
		},
		{
			name:     "the default strategy replaces a list nested in a map",
			strategy: "",
			values:   []any{map[string]any{"n": []any{"a"}}, map[string]any{"n": []any{"b"}}},
			want:     map[string]any{"n": []any{"b"}},
		},
		{
			name:     "merge merges a list nested in a list item by index",
			strategy: ListMergeStrategyMerge,
			values: []any{
				[]any{map[string]any{"n": []any{map[string]any{"x": 1}}, "k": "a"}},
				[]any{map[string]any{"n": []any{map[string]any{"y": 2}}}},
			},
			want: []any{map[string]any{"n": []any{map[string]any{"x": 1, "y": 2}}, "k": "a"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: tc.strategy}}
			got, err := MergeDeferredValues(deferredValues(tc.values...), config)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestMergeDeferredValues_NestedListsDoNotAliasInputs verifies that a merged nested list shares no container
// with the deferred values it was merged from, in either direction.
func TestMergeDeferredValues_NestedListsDoNotAliasInputs(t *testing.T) {
	first := map[string]any{"n": []any{map[string]any{"x": 1}}}
	second := map[string]any{"n": []any{map[string]any{"y": 2}}}
	config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: ListMergeStrategyAppend}}

	got, err := MergeDeferredValues(deferredValues(first, second), config)
	require.NoError(t, err)

	merged := got.(map[string]any)["n"].([]any)
	require.Len(t, merged, 2)
	merged[0].(map[string]any)["x"] = "changed"
	merged[1].(map[string]any)["y"] = "changed"
	assert.Equal(t, 1, first["n"].([]any)[0].(map[string]any)["x"])
	assert.Equal(t, 2, second["n"].([]any)[0].(map[string]any)["y"])

	again, err := MergeDeferredValues(deferredValues(first, second), config)
	require.NoError(t, err)
	second["n"].([]any)[0].(map[string]any)["y"] = "mutated"
	assert.Equal(t, 2, again.(map[string]any)["n"].([]any)[1].(map[string]any)["y"])
}

// TestMergeDeferredValues_MapsAboveAListMergeForEveryStrategy verifies that, under every list merge strategy,
// values fold in precedence order by type: maps that follow a list and an unevaluated function still merge with
// each other, and consecutive lists still combine according to the strategy.
func TestMergeDeferredValues_MapsAboveAListMergeForEveryStrategy(t *testing.T) {
	function := "!aws.cloudformation.output stack output"
	for _, strategy := range []string{ListMergeStrategyAppend, ListMergeStrategyReplace, ListMergeStrategyMerge, ""} {
		t.Run("maps above a list and a function with strategy "+strategy, func(t *testing.T) {
			config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: strategy}}
			values := deferredValues([]any{"old"}, function, map[string]any{"a": 1}, map[string]any{"b": 2})
			values[1].IsFunction = true
			got, err := MergeDeferredValues(values, config)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"a": 1, "b": 2}, got)
		})
	}

	lists := []struct {
		strategy string
		want     any
	}{
		{strategy: ListMergeStrategyAppend, want: []any{"a", "b", "c"}},
		{strategy: ListMergeStrategyReplace, want: []any{"c"}},
	}
	for _, tc := range lists {
		t.Run("consecutive lists with strategy "+tc.strategy, func(t *testing.T) {
			config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: tc.strategy}}
			got, err := MergeDeferredValues(deferredValues([]any{"a"}, []any{"b"}, []any{"c"}), config)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("a list above a map replaces it", func(t *testing.T) {
		config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: ListMergeStrategyAppend}}
		got, err := MergeDeferredValues(deferredValues([]any{"a"}, map[string]any{"k": 1}, []any{"b"}), config)
		require.NoError(t, err)
		assert.Equal(t, []any{"b"}, got)
	})

	t.Run("append without any container keeps the last value", func(t *testing.T) {
		got, err := mergeSlices(deferredValues("x", "y"), ListMergeStrategyAppend)
		require.NoError(t, err)
		assert.Equal(t, "y", got)
	})

	t.Run("an unknown strategy is an error", func(t *testing.T) {
		config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "bogus"}}
		_, err := MergeDeferredValues(deferredValues([]any{"a"}, []any{"b"}), config)
		require.ErrorIs(t, err, errUtils.ErrUnknownListMergeStrategy)
	})
}
