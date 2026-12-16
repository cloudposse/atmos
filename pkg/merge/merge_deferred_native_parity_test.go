package merge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const parityLookup = "!aws.cloudformation.output network VpcId"

// lookupProcessor returns a processor that resolves parityLookup to lookupResult, records every evaluated
// value, and resolves any other value through others.
func lookupProcessor(lookupResult any, others map[string]any, evaluated *[]string) *mockYAMLProcessor {
	return &mockYAMLProcessor{processFunc: func(value string) (any, error) {
		*evaluated = append(*evaluated, value)
		if value == parityLookup {
			return lookupResult, nil
		}
		if result, ok := others[value]; ok {
			return result, nil
		}
		return value, nil
	}}
}

// TestIsAtmosYAMLFunction_UsesTheCompleteTagBoundary verifies that a string that merely starts with a
// deferred tag name is not taken for that function, as the evaluator does not take it for one.
func TestIsAtmosYAMLFunction_UsesTheCompleteTagBoundary(t *testing.T) {
	assert.True(t, isAtmosYAMLFunction(parityLookup))
	assert.True(t, isAtmosYAMLFunction("!aws.cloudformation.output"))
	assert.False(t, isAtmosYAMLFunction("!aws.cloudformation.output-suffix"))
	assert.False(t, isAtmosYAMLFunction("!aws.cloudformation.outputs stack out"))
	assert.False(t, isAtmosYAMLFunction("!terraform.output_x"))
	assert.True(t, isAtmosYAMLFunction("!store.get ssm key"))
	assert.True(t, isAtmosYAMLFunction("!labels.keys"))
}

// TestApplyDeferredMerges_LiteralWithATagPrefixReplacesALookup verifies that a literal string that only starts
// with a deferred tag name replaces a lower lookup, so the lookup is never evaluated.
func TestApplyDeferredMerges_LiteralWithATagPrefixReplacesALookup(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyReplace)
	result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
		{"x": parityLookup},
		{"x": "!aws.cloudformation.output-suffix"},
	})
	require.NoError(t, err)

	processor := &mockYAMLProcessor{processFunc: func(string) (any, error) { return nil, errUnusedLookup }}
	require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
	assert.Equal(t, "!aws.cloudformation.output-suffix", result["x"])
}

// TestApplyDeferredMerges_AppendAboveALookup verifies that an !append list above a lookup appends to the
// lookup's list result, replaces a result that is not a list, and never writes back the internal wrapper.
func TestApplyDeferredMerges_AppendAboveALookup(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyReplace)
	inputs := func() []map[string]any {
		return []map[string]any{
			{"x": parityLookup},
			{"x": u.WrapWithAppendTag([]any{"new"})},
		}
	}

	t.Run("structural write-back keeps the list", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
		assert.Equal(t, []any{"new"}, result["x"])
	})

	t.Run("a list result is appended to", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor([]any{"old"}, nil, &evaluated)))
		assert.Equal(t, []any{"old", "new"}, result["x"])
	})

	t.Run("a scalar result is replaced", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor("vpc-1", nil, &evaluated)))
		assert.Equal(t, []any{"new"}, result["x"])
	})

	t.Run("a nested append under a map", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": parityLookup},
			{"x": map[string]any{"items": u.WrapWithAppendTag([]any{"new"}), "fresh": u.WrapWithAppendTag([]any{"f"})}},
		})
		require.NoError(t, err)
		evaluated := []string{}
		lookupResult := map[string]any{"items": []any{"old"}}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor(lookupResult, nil, &evaluated)))
		assert.Equal(t, map[string]any{"items": []any{"old", "new"}, "fresh": []any{"f"}}, result["x"])
		assert.Equal(t, map[string]any{"items": []any{"old"}}, lookupResult, "the function result is not modified")
	})
}

// TestApplyDeferredMerges_AppendStrategyFoldsScalarResults verifies that, under the append strategy, a scalar
// function result replaces the lists below it, and a later list replaces the scalar, as in native merging.
func TestApplyDeferredMerges_AppendStrategyFoldsScalarResults(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyAppend)

	t.Run("a scalar result replaces a lower list", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": []any{"old"}},
			{"x": parityLookup},
		})
		require.NoError(t, err)
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor("vpc-1", nil, &evaluated)))
		assert.Equal(t, "vpc-1", result["x"])
	})

	t.Run("a list above a scalar result replaces it", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": []any{"old"}},
			{"x": parityLookup},
			{"x": []any{"new"}},
		})
		require.NoError(t, err)
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor("vpc-1", nil, &evaluated)))
		assert.Equal(t, []any{"new"}, result["x"])
	})

	t.Run("lists still append", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": []any{"old"}},
			{"x": parityLookup},
		})
		require.NoError(t, err)
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor([]any{"new"}, nil, &evaluated)))
		assert.Equal(t, []any{"old", "new"}, result["x"])
	})
}

// TestApplyDeferredMerges_MergeStrategyKeepsNonMapListItems verifies that, under the merge strategy, an
// overlapping list item changes only when both items are maps, as in native merging.
func TestApplyDeferredMerges_MergeStrategyKeepsNonMapListItems(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyMerge)

	t.Run("lists nested in deferred maps", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"n": []any{"base"}}},
			{"x": map[string]any{"n": []any{"overlay"}}},
			{"x": parityLookup},
		})
		require.NoError(t, err)
		// Native merging of the two concrete layers keeps the base item.
		require.Equal(t, map[string]any{"n": []any{"base"}}, mustNativeMerge(t, map[string]any{"n": []any{"base"}}, map[string]any{"n": []any{"overlay"}}))

		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor(map[string]any{"other": "value"}, nil, &evaluated)))
		assert.Equal(t, map[string]any{"n": []any{"base"}, "other": "value"}, result["x"])
	})

	t.Run("overlapping lists, maps and extra items", func(t *testing.T) {
		merged, err := mergeSlicesMergeStrategy([]*DeferredValue{
			{Value: []any{[]any{"a"}, map[string]any{"k": 1}, "keep"}},
			{Value: []any{[]any{"b"}, map[string]any{"j": 2}, "drop", "extra"}},
		})
		require.NoError(t, err)
		assert.Equal(t, []any{[]any{"a"}, map[string]any{"k": 1, "j": 2}, "keep", "extra"}, merged)
	})
}

// mustNativeMerge merges two maps at the same key with the native merge strategy "merge".
func mustNativeMerge(t *testing.T, lower, upper map[string]any) map[string]any {
	t.Helper()
	merged, err := Merge(replacementConfig(ListMergeStrategyMerge), []map[string]any{{"x": lower}, {"x": upper}})
	require.NoError(t, err)
	return merged["x"].(map[string]any)
}

// TestApplyDeferredMerges_FunctionParentReturningAMapKeepsALowerChild verifies that a lower deferred child
// merges under a map that a higher function returns for its parent, as it would under a literal map, and that
// the child is never evaluated when the parent's result replaces it.
func TestApplyDeferredMerges_FunctionParentReturningAMapKeepsALowerChild(t *testing.T) {
	const child = "!env FOO"
	const parent = "!labels"
	cfg := replacementConfig(ListMergeStrategyReplace)
	inputs := func() []map[string]any {
		return []map[string]any{
			{"x": map[string]any{"child": child}},
			{"x": parent},
		}
	}

	t.Run("the child merges under the parent's map", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		evaluated := []string{}
		processor := lookupProcessor(nil, map[string]any{parent: map[string]any{"team": "platform"}, child: "foo"}, &evaluated)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
		assert.Equal(t, map[string]any{"child": "foo", "team": "platform"}, result["x"])
	})

	t.Run("the parent's own child wins without evaluating the lower one", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		evaluated := []string{}
		processor := lookupProcessor(nil, map[string]any{parent: map[string]any{"child": "other"}, child: "foo"}, &evaluated)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
		assert.Equal(t, map[string]any{"child": "other"}, result["x"])
		assert.Equal(t, []string{parent}, evaluated)
	})

	t.Run("a scalar result discards the child without evaluating it", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		evaluated := []string{}
		processor := lookupProcessor(nil, map[string]any{parent: "scalar", child: "foo"}, &evaluated)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
		assert.Equal(t, "scalar", result["x"])
		assert.Equal(t, []string{parent}, evaluated)
	})

	t.Run("a function parent below the child does not shadow it", func(t *testing.T) {
		const lowParent = "!template 'low'"
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": lowParent},
			{"x": map[string]any{"child": child}},
			{"x": parent},
		})
		require.NoError(t, err)
		evaluated := []string{}
		processor := lookupProcessor(nil, map[string]any{
			lowParent: map[string]any{"low": 1}, parent: map[string]any{"team": "platform"}, child: "foo",
		}, &evaluated)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
		assert.Equal(t, map[string]any{"low": 1, "child": "foo", "team": "platform"}, result["x"])
	})

	t.Run("a concrete scalar above the parent still drops the child at merge time", func(t *testing.T) {
		_, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": child}},
			{"x": parent},
			{"x": "literal"},
		})
		require.NoError(t, err)
		assert.NotContains(t, dctx.GetDeferredValues(), "x.child")
	})

	t.Run("a filtered-out parent never makes the child write through a scalar", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, inputs())
		require.NoError(t, err)
		delete(dctx.GetDeferredValues(), "x")
		result["x"] = "resolved elsewhere"
		evaluated := []string{}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor(nil, map[string]any{child: "foo"}, &evaluated)))
		assert.Equal(t, "resolved elsewhere", result["x"])
	})
}

// removalMarker is a processor result that removes the key holding it, as the result of !unset does.
type removalMarker struct{}

func (removalMarker) RemovesKey() bool { return true }

// TestApplyDeferredMerges_UnsetRemovesTheKey verifies that an !unset above a lookup leaves the key absent after
// resolution, that a nested !unset removes its key from the merged map, and that an explicit null stays.
func TestApplyDeferredMerges_UnsetRemovesTheKey(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyReplace)
	failing := &mockYAMLProcessor{processFunc: func(string) (any, error) { return nil, errUnusedLookup }}

	t.Run("unset at the path", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": parityLookup, "keep": 1}, {"x": "!unset"}})
		require.NoError(t, err)
		delete(result, "x") // The document pass removed the key before resolution.
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, failing))
		assert.NotContains(t, result, "x")
		assert.Equal(t, 1, result["keep"])
	})

	t.Run("unset at a nested path whose parent is gone", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"y": parityLookup}},
			{"x": map[string]any{"y": "!unset"}},
		})
		require.NoError(t, err)
		delete(result, "x")
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, failing))
		assert.NotContains(t, result, "x")
	})

	t.Run("structural write-back keeps the marker for the document pass", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": parityLookup}, {"x": "!unset"}})
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
		assert.Equal(t, "!unset", result["x"])
	})

	t.Run("explicit null stays present", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": parityLookup}, {"x": nil}})
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, failing))
		assert.Contains(t, result, "x")
		assert.Nil(t, result["x"])
	})

	t.Run("nested unset in a merged map and list", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": parityLookup},
			{"x": map[string]any{"b": "!unset", "list": []any{"keep", "!unset"}}},
		})
		require.NoError(t, err)
		evaluated := []string{}
		lookupResult := map[string]any{"a": 1, "b": 2}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, lookupProcessor(lookupResult, nil, &evaluated)))
		assert.Equal(t, map[string]any{"a": 1, "list": []any{"keep"}}, result["x"])
		assert.Equal(t, map[string]any{"a": 1, "b": 2}, lookupResult)
	})

	t.Run("a processor's removal marker", func(t *testing.T) {
		assert.True(t, isRemoval(removalMarker{}, false))
		assert.Equal(t, map[string]any{"a": 1, "l": []any{}}, withoutRemovals(map[string]any{"a": 1, "b": removalMarker{}, "l": []any{removalMarker{}}}, false))
	})

	t.Run("an untagged string is a literal under explicit tags", func(t *testing.T) {
		assert.False(t, isRemoval("!unset", true))
		assert.True(t, isRemoval((yamlsource.Source{Tag: "!unset"}).Encode(), true))
		assert.False(t, isRemoval("!unsettled", false))
		assert.False(t, isRemoval(1, false))
	})
}

// TestAppendToListAndDeleteValueAtPath covers the list and map edge cases of the deferred write-back helpers.
func TestAppendToListAndDeleteValueAtPath(t *testing.T) {
	items := []any{map[string]any{"k": 1}}
	assert.Equal(t, []any{"a", map[string]any{"k": 1}}, appendToList([]any{"a"}, items))
	replaced := appendToList(map[string]any{"m": 1}, items)
	assert.Equal(t, items, replaced, "a value that is not a list is replaced by the items")
	replaced.([]any)[0].(map[string]any)["k"] = 2
	assert.Equal(t, 1, items[0].(map[string]any)["k"], "the items are copied")

	data := map[string]any{"a": map[string]any{"b": 1, "c": 2}, "s": "scalar"}
	deleteValueAtPath(data, []string{"a", "b"})
	deleteValueAtPath(data, []string{"s", "x"})
	deleteValueAtPath(data, []string{"missing", "x"})
	assert.Equal(t, map[string]any{"a": map[string]any{"c": 2}, "s": "scalar"}, data)
}
