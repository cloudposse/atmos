package merge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

var errUnusedLookup = errors.New("unused lookup failed")

func replacementConfig(strategy string) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{
		Edition:  "2026-10-19",
		Settings: schema.AtmosSettings{ListMergeStrategy: strategy},
	}
}

// TestApplyDeferredMerges_SkipsFunctionsReplacedByAConcreteScalar verifies that a function replaced
// completely by a higher-precedence scalar is not evaluated, so a lookup that would fail cannot abort the
// path the scalar settles, while a function that still contributes is evaluated.
func TestApplyDeferredMerges_SkipsFunctionsReplacedByAConcreteScalar(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"
	cfg := replacementConfig(ListMergeStrategyReplace)

	t.Run("a scalar above the function wins and the function is not evaluated", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"vpc": lookup},
			{"vpc": "vpc-static"},
		})
		require.NoError(t, err)
		calls := 0
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
			calls++
			return nil, errUnusedLookup
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, "vpc-static", result["vpc"])
		assert.Zero(t, calls)
	})

	t.Run("a function above the scalar is still evaluated", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"vpc": "vpc-static"},
			{"vpc": lookup},
		})
		require.NoError(t, err)
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) { return "vpc-resolved", nil }}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, "vpc-resolved", result["vpc"])
	})

	t.Run("a function above a replacing scalar is evaluated and the one below is not", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"vpc": "!aws.cloudformation.output old VpcId"},
			{"vpc": "vpc-static"},
			{"vpc": lookup},
		})
		require.NoError(t, err)
		var evaluated []string
		processor := &mockYAMLProcessor{processFunc: func(value string) (any, error) {
			evaluated = append(evaluated, value)
			return "vpc-resolved", nil
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, "vpc-resolved", result["vpc"])
		assert.Equal(t, []string{lookup}, evaluated)
	})

	t.Run("a map above the function still merges and the function is evaluated", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"vpc": lookup},
			{"vpc": map[string]any{"cidr": "10.0.0.0/16"}},
		})
		require.NoError(t, err)
		calls := 0
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
			calls++
			return map[string]any{"id": "vpc-1"}, nil
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, 1, calls)
		assert.Equal(t, map[string]any{"id": "vpc-1", "cidr": "10.0.0.0/16"}, result["vpc"])
	})
}

// TestApplyDeferredMerges_LaterLayersWinAfterATypeChange verifies that a value that changes the type at a
// path does not hide the layers above it, for maps and for lists merged by index.
func TestApplyDeferredMerges_LaterLayersWinAfterATypeChange(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"

	t.Run("map, function, scalar keeps the scalar", func(t *testing.T) {
		cfg := replacementConfig(ListMergeStrategyReplace)
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"a": 1}},
			{"x": lookup},
			{"x": "final"},
		})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Equal(t, "final", result["x"])
	})

	t.Run("map, function keeps the function", func(t *testing.T) {
		cfg := replacementConfig(ListMergeStrategyReplace)
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"a": 1}},
			{"x": lookup},
		})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Equal(t, lookup, result["x"])
	})

	t.Run("map, scalar, map merges the last map over a copy and leaves the inputs alone", func(t *testing.T) {
		first := map[string]any{"a": 1}
		last := map[string]any{"b": 2}
		merged, err := mergeDeferredMapsForTest([]*DeferredValue{{Value: first}, {Value: "scalar"}, {Value: last}})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"b": 2}, merged)

		merged.(map[string]any)["c"] = 3
		assert.Equal(t, map[string]any{"b": 2}, last, "the result is a copy")
		assert.Equal(t, map[string]any{"a": 1}, first)
	})

	t.Run("list, function, scalar keeps the scalar", func(t *testing.T) {
		cfg := replacementConfig(ListMergeStrategyMerge)
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": []any{"a"}},
			{"x": lookup},
			{"x": "final"},
		})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Equal(t, "final", result["x"])
	})

	t.Run("list, scalar, list merges the last list over a copy", func(t *testing.T) {
		first := []any{"a"}
		last := []any{"b", "c"}
		merged, err := mergeSlicesMergeStrategy([]*DeferredValue{{Value: first}, {Value: "scalar"}, {Value: last}})
		require.NoError(t, err)
		assert.Equal(t, []any{"b", "c"}, merged)

		merged.([]any)[0] = "changed"
		assert.Equal(t, []any{"b", "c"}, last, "the result is a copy")
		assert.Equal(t, []any{"a"}, first)
	})

	t.Run("lists keep merging by index", func(t *testing.T) {
		merged, err := mergeSlicesMergeStrategy([]*DeferredValue{
			{Value: []any{map[string]any{"a": 1}}},
			{Value: []any{map[string]any{"b": 2}, "extra"}},
		})
		require.NoError(t, err)
		assert.Equal(t, []any{map[string]any{"a": 1, "b": 2}, "extra"}, merged)
	})
}

// TestApplyDeferredMerges_SurvivingContainersMergeAfterAScalarCutoff verifies that the containers above a
// replacing scalar still merge with each other, as ordinary merging does.
func TestApplyDeferredMerges_SurvivingContainersMergeAfterAScalarCutoff(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"

	t.Run("maps", func(t *testing.T) {
		cfg := replacementConfig(ListMergeStrategyReplace)
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": lookup},
			{"x": "reset"},
			{"x": map[string]any{"a": 1}},
			{"x": map[string]any{"b": 2}},
		})
		require.NoError(t, err)
		calls := 0
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
			calls++
			return nil, errUnusedLookup
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, map[string]any{"a": 1, "b": 2}, result["x"])
		assert.Zero(t, calls)
	})

	t.Run("lists merged by index", func(t *testing.T) {
		values := []*DeferredValue{
			{Value: "reset"},
			{Value: []any{map[string]any{"a": 1}}},
			{Value: []any{map[string]any{"b": 2}}},
		}
		merged, err := MergeDeferredValues(values, replacementConfig(ListMergeStrategyMerge))
		require.NoError(t, err)
		assert.Equal(t, []any{map[string]any{"a": 1, "b": 2}}, merged)
	})
}

// TestRestartedMergesDoNotAliasTheirInputs verifies that merging over a value that restarted a merge after a
// type change never writes into that value's nested containers.
func TestRestartedMergesDoNotAliasTheirInputs(t *testing.T) {
	t.Run("maps", func(t *testing.T) {
		third := map[string]any{"n": map[string]any{"a": 1}}
		merged, err := mergeDeferredMapsForTest([]*DeferredValue{
			{Value: map[string]any{"seed": 1}},
			{Value: "!aws.cloudformation.output network VpcId"},
			{Value: third},
			{Value: map[string]any{"n": map[string]any{"b": 2}}},
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"n": map[string]any{"a": 1, "b": 2}}, merged)
		assert.Equal(t, map[string]any{"n": map[string]any{"a": 1}}, third)
	})

	t.Run("lists", func(t *testing.T) {
		third := []any{map[string]any{"n": map[string]any{"a": 1}}}
		merged, err := mergeSlicesMergeStrategy([]*DeferredValue{
			{Value: []any{"seed"}},
			{Value: "!aws.cloudformation.output network VpcId"},
			{Value: third},
			{Value: []any{map[string]any{"n": map[string]any{"b": 2}}}},
		})
		require.NoError(t, err)
		assert.Equal(t, []any{map[string]any{"n": map[string]any{"a": 1, "b": 2}}}, merged)
		assert.Equal(t, []any{map[string]any{"n": map[string]any{"a": 1}}}, third)
	})
}

// TestSurvivingContainersDoNotAliasLaterInputs verifies that containers merged after the first surviving one
// are copied before they are inserted, so a later merge never writes into a caller-owned nested value.
func TestSurvivingContainersDoNotAliasLaterInputs(t *testing.T) {
	t.Run("maps", func(t *testing.T) {
		third := map[string]any{"n": map[string]any{"a": 1}}
		fourth := map[string]any{"n": map[string]any{"b": 2}}
		merged, err := mergeDeferredMapsForTest([]*DeferredValue{
			{Value: map[string]any{}},
			{Value: third},
			{Value: fourth},
		})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"n": map[string]any{"a": 1, "b": 2}}, merged)
		assert.Equal(t, map[string]any{"n": map[string]any{"a": 1}}, third)
		assert.Equal(t, map[string]any{"n": map[string]any{"b": 2}}, fourth)

		// Mutating the result must not reach the inputs either.
		merged.(map[string]any)["n"].(map[string]any)["a"] = 99
		assert.Equal(t, map[string]any{"n": map[string]any{"a": 1}}, third)
	})

	t.Run("lists", func(t *testing.T) {
		second := []any{map[string]any{"n": map[string]any{"a": 1}}}
		third := []any{map[string]any{"n": map[string]any{"b": 2}}, map[string]any{"n": map[string]any{"c": 3}}}
		merged, err := mergeSlicesMergeStrategy([]*DeferredValue{
			{Value: []any{}},
			{Value: second},
			{Value: third},
		})
		require.NoError(t, err)
		assert.Equal(t, []any{
			map[string]any{"n": map[string]any{"a": 1, "b": 2}},
			map[string]any{"n": map[string]any{"c": 3}},
		}, merged)
		assert.Equal(t, []any{map[string]any{"n": map[string]any{"a": 1}}}, second)
		assert.Equal(t, []any{map[string]any{"n": map[string]any{"b": 2}}, map[string]any{"n": map[string]any{"c": 3}}}, third)

		merged.([]any)[1].(map[string]any)["n"].(map[string]any)["c"] = 99
		assert.Equal(t, map[string]any{"n": map[string]any{"c": 3}}, third[1])
	})
}

// TestApplyDeferredMerges_ReusesResolvedFunctionAboveALowerNull verifies that a function that an earlier pass
// already resolved is not executed again just because a lower layer holds an explicit null, and that a null
// above the function still replaces it.
func TestApplyDeferredMerges_ReusesResolvedFunctionAboveALowerNull(t *testing.T) {
	const lookup = "!exec echo hi"
	cfg := replacementConfig(ListMergeStrategyReplace)

	t.Run("lower null reuses the resolved value", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": nil}, {"x": lookup}})
		require.NoError(t, err)
		result["x"] = "already resolved"
		calls := 0
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
			calls++
			return "again", nil
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Zero(t, calls)
		assert.Equal(t, "already resolved", result["x"])
	})

	t.Run("null above the function still replaces it", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": lookup}, {"x": nil}})
		require.NoError(t, err)
		result["x"] = "already resolved"
		calls := 0
		processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
			calls++
			return "again", nil
		}}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Zero(t, calls)
		assert.Nil(t, result["x"])
	})
}

// TestApplyDeferredMerges_ContainersMergeAfterAContainerTypeChange verifies that the merge operation follows
// the type of the value merged so far: maps merge into maps and lists into lists after a replacement changed
// the type, in either direction.
func TestApplyDeferredMerges_ContainersMergeAfterAContainerTypeChange(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"

	tests := []struct {
		name     string
		strategy string
		layers   []any
		want     any
	}{
		{
			name: "list, function, maps", strategy: ListMergeStrategyMerge,
			layers: []any{[]any{0}, lookup, map[string]any{"a": 1}, map[string]any{"b": 2}},
			want:   map[string]any{"a": 1, "b": 2},
		},
		{
			name: "map, function, lists", strategy: ListMergeStrategyMerge,
			layers: []any{map[string]any{"a": 1}, lookup, []any{map[string]any{"a": 1}}, []any{map[string]any{"b": 2}}},
			want:   []any{map[string]any{"a": 1, "b": 2}},
		},
		{
			name: "map, function, lists appended", strategy: ListMergeStrategyAppend,
			layers: []any{map[string]any{"a": 1}, lookup, []any{"x"}, []any{"y"}},
			want:   []any{"x", "y"},
		},
		{
			name: "map, function, lists replaced", strategy: ListMergeStrategyReplace,
			layers: []any{map[string]any{"a": 1}, lookup, []any{"x"}, []any{"y"}},
			want:   []any{"y"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := replacementConfig(tt.strategy)
			inputs := make([]map[string]any, 0, len(tt.layers))
			for _, layer := range tt.layers {
				inputs = append(inputs, map[string]any{"x": layer})
			}
			result, dctx, err := MergeWithDeferred(cfg, inputs)
			require.NoError(t, err)

			require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

			assert.Equal(t, tt.want, result["x"])
		})
	}
}

// TestApplyDeferredMerges_QuotedStringReplacesAParentUnderExplicitTags verifies that, under the edition with
// explicit YAML tags, a quoted function-like string is a concrete value that replaces its parent, so a lower
// layer's deferred child is discarded as it is for any other literal, while a real tagged function above the
// parent keeps the child.
func TestApplyDeferredMerges_QuotedStringReplacesAParentUnderExplicitTags(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyReplace)
	cfg.Edition = "2026-10-20"
	child := (yamlsource.Source{Tag: "!aws.cloudformation.output", Argument: "network VpcId"}).Encode()

	t.Run("quoted function-like string", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": child}},
			{"x": "!env FOO"},
		})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Equal(t, "!env FOO", result["x"])
	})

	t.Run("plain literal", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": child}},
			{"x": "static"},
		})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Equal(t, "static", result["x"])
	})
}

// TestApplyDeferredMerges_ExplicitNullReplacesAFunction verifies that a higher layer's explicit null wins over a
// lower layer's function, as ordinary merging does, and that the function is never evaluated, while a function
// above the null still wins.
func TestApplyDeferredMerges_ExplicitNullReplacesAFunction(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"
	cfg := replacementConfig(ListMergeStrategyReplace)

	tests := []struct {
		name   string
		inputs []map[string]any
		want   any
	}{
		{"null above the function", []map[string]any{{"x": lookup}, {"x": nil}}, nil},
		{"function above the null", []map[string]any{{"x": nil}, {"x": lookup}}, "resolved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, dctx, err := MergeWithDeferred(cfg, tt.inputs)
			require.NoError(t, err)
			var evaluated []string
			processor := &mockYAMLProcessor{processFunc: func(value string) (any, error) {
				evaluated = append(evaluated, value)
				return "resolved", nil
			}}

			require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

			assert.Contains(t, result, "x")
			assert.Equal(t, tt.want, result["x"])
			if tt.want == nil {
				assert.Empty(t, evaluated, "the replaced function is not evaluated")
			}
		})
	}

	t.Run("write-back without a processor keeps the null", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{{"x": lookup}, {"x": nil}})
		require.NoError(t, err)

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))

		assert.Contains(t, result, "x")
		assert.Nil(t, result["x"])
	})
}

// TestApplyDeferredMerges_DiscardsChildrenOfAReplacedParent verifies that a deferred child below a parent that
// a higher layer replaces with a concrete value is dropped, for every post-merge function, so the result matches
// ordinary merging and nothing below the replaced parent is evaluated.
func TestApplyDeferredMerges_DiscardsChildrenOfAReplacedParent(t *testing.T) {
	cfg := replacementConfig(ListMergeStrategyReplace)
	functions := []string{"!aws.cloudformation.output network VpcId", "!template 'value'", "!terraform.output vpc id"}

	for _, function := range functions {
		for _, replacement := range []any{"static", nil, []any{"a"}, 7} {
			result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
				{"x": map[string]any{"child": function}},
				{"x": replacement},
			})
			require.NoError(t, err)
			evaluated := 0
			processor := &mockYAMLProcessor{processFunc: func(string) (any, error) {
				evaluated++
				return "resolved", nil
			}}

			require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
			require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

			assert.Equal(t, replacement, result["x"], "%s replaced by %v", function, replacement)
			assert.Zero(t, evaluated)
		}
	}

	t.Run("a child whose parent map survives is kept", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": "!aws.cloudformation.output network VpcId"}},
			{"x": map[string]any{"other": 1}},
		})
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
		assert.Equal(t, map[string]any{"child": "!aws.cloudformation.output network VpcId", "other": 1}, result["x"])
	})

	t.Run("a child contributed above the replacement is kept", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": "!template 'low'"}},
			{"x": "static"},
			{"x": map[string]any{"child": "!template 'high'"}},
		})
		require.NoError(t, err)
		processor := &mockYAMLProcessor{processFunc: func(value string) (any, error) { return value, nil }}

		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))

		assert.Equal(t, map[string]any{"child": "!template 'high'"}, result["x"])
	})
}

// mergeDeferredMapsForTest merges with the default list merge strategy.
func mergeDeferredMapsForTest(values []*DeferredValue) (interface{}, error) {
	return mergeDeferredMaps(values, ListMergeStrategyReplace)
}

// TestApplyDeferredMerges_FunctionParentDiscardsLowerDeferredChild verifies that a function that replaces a parent
// wins over a lower layer's deferred child, as a literal does, so write-back without a processor succeeds and
// nothing under the parent is evaluated, while a function child above a surviving map is kept.
func TestApplyDeferredMerges_FunctionParentDiscardsLowerDeferredChild(t *testing.T) {
	const lookup = "!aws.cloudformation.output network VpcId"
	const parent = "!template 'parent'"
	cfg := replacementConfig(ListMergeStrategyReplace)

	t.Run("function parent above a function child", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"child": lookup}},
			{"x": parent},
		})
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
		assert.Equal(t, parent, result["x"])

		evaluated := []string{}
		processor := &mockYAMLProcessor{processFunc: func(value string) (any, error) {
			evaluated = append(evaluated, value)
			return "resolved", nil
		}}
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, processor))
		assert.Equal(t, []string{parent}, evaluated, "only the parent's function is evaluated")
		assert.Equal(t, "resolved", result["x"])
	})

	t.Run("function child above a surviving map is kept", func(t *testing.T) {
		result, dctx, err := MergeWithDeferred(cfg, []map[string]any{
			{"x": map[string]any{"a": 1}},
			{"x": map[string]any{"child": lookup}},
		})
		require.NoError(t, err)
		require.NoError(t, ApplyDeferredMerges(dctx, result, cfg, nil))
		assert.Equal(t, map[string]any{"a": 1, "child": lookup}, result["x"])
	})
}
