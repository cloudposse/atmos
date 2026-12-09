package merge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
)

// Programs that embed Atmos merge public results, which hold unevaluated YAML functions as
// yamlsource.Unevaluated values (for example terraform-provider-utils, data
// "utils_deep_merge_yaml"). The merge must keep them, so they still marshal as their tags.
func TestMergeKeepsUnevaluatedFunctions(t *testing.T) {
	// An Unevaluated value merges exactly like a scalar string in the same position.
	functions := map[string]yamlsource.Unevaluated{
		"region": {Tag: "!env", Arg: "AWS_REGION"},
		"A":      {Tag: "!env", Arg: "A"},
		"B":      {Tag: "!env", Arg: "B"},
	}
	inputs := func(value func(string) any) []map[string]any {
		return []map[string]any{
			{"vars": map[string]any{"region": value("region"), "list": []any{value("A")}}},
			{"vars": map[string]any{"name": "x", "list": []any{value("B")}}},
		}
	}
	asString := func(name string) any { return name }
	asFunction := func(name string) any { return functions[name] }

	for _, appendSlice := range []bool{false, true} {
		for _, sliceDeepCopy := range []bool{false, true} {
			withStrings, err := MergeWithOptions(nil, inputs(asString), appendSlice, sliceDeepCopy)
			require.NoError(t, err)
			withFunctions, err := MergeWithOptions(nil, inputs(asFunction), appendSlice, sliceDeepCopy)
			require.NoError(t, err)
			assert.Equal(t, replaceStrings(withStrings, functions), withFunctions, "append=%v deep=%v", appendSlice, sliceDeepCopy)
		}
	}

	// A single input takes the copy-only path.
	region := functions["region"]
	single, err := MergeWithOptions(nil, []map[string]any{{"region": region}}, false, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"region": region}, single)

	// A later input still overrides an unevaluated function.
	overridden, err := MergeWithOptions(nil, []map[string]any{{"region": region}, {"region": "us-east-2"}}, false, false)
	require.NoError(t, err)
	assert.Equal(t, "us-east-2", overridden["region"])
}

// A pointer to an Unevaluated value is the same leaf: it replaces a map, it is never merged
// into one field by field, and the result does not share it with the input.
func TestMergeKeepsUnevaluatedPointers(t *testing.T) {
	function := &yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}
	inputs := []map[string]any{
		{"region": map[string]any{"Tag": "keep", "other": "x"}},
		{"region": function},
	}
	for _, sliceDeepCopy := range []bool{false, true} {
		merged, err := MergeWithOptions(nil, inputs, false, sliceDeepCopy)
		require.NoError(t, err)
		got, ok := merged["region"].(*yamlsource.Unevaluated)
		require.True(t, ok, "the pointer must stay a leaf, got %#v", merged["region"])
		assert.Equal(t, *function, *got)
		got.Arg = "CHANGED"
		assert.Equal(t, "AWS_REGION", function.Arg, "the result must not share the input's value")
	}

	// A single input takes the copy-only path.
	single, err := MergeWithOptions(nil, []map[string]any{{"region": function}}, false, false)
	require.NoError(t, err)
	copied, ok := single["region"].(*yamlsource.Unevaluated)
	require.True(t, ok)
	assert.NotSame(t, function, copied)
	assert.Equal(t, *function, *copied)
}

// replaceStrings returns value with each string that names a function replaced by the function.
func replaceStrings(value any, functions map[string]yamlsource.Unevaluated) any {
	switch v := value.(type) {
	case string:
		if function, ok := functions[v]; ok {
			return function
		}
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = replaceStrings(item, functions)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = replaceStrings(item, functions)
		}
		return out
	default:
		return v
	}
}
