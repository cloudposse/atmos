package spacelift

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// labeledStacks is one stack with one Spacelift-enabled component whose explicit labels are labels.
func labeledStacks(labels any) map[string]any {
	return map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{},
						"settings": map[string]any{
							"spacelift": map[string]any{
								"workspace_enabled": true,
								"stack_name":        "dev-app",
								"labels":            labels,
							},
						},
					},
				},
			},
		},
	}
}

func transformLabeled(stacks map[string]any) (map[string]any, error) {
	config := &schema.AtmosConfiguration{}
	return TransformStackConfigToSpaceliftStacks(config, stacks, "stacks/%s.yaml", "", "", false, nil)
}

func TestTransformStackConfigToSpaceliftStacksAcceptsUnevaluatedLabels(t *testing.T) {
	// Public stack output holds a tagged label as yamlsource.Unevaluated; passing that output in
	// must not panic, and the label reads as the text the internal pipeline produces.
	stacks := labeledStacks([]any{"team:platform", yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}})
	result, err := transformLabeled(stacks)
	require.NoError(t, err)

	stack, ok := result["dev-app"].(map[string]any)
	require.True(t, ok, "the stack is in the result: %v", result)
	labels, ok := stack["labels"].([]string)
	require.True(t, ok, "labels: %#v", stack["labels"])
	assert.Contains(t, labels, "team:platform")
	assert.Contains(t, labels, "!env AWS_REGION")
}

func TestTransformStackConfigToSpaceliftStacksRejectsInvalidLabels(t *testing.T) {
	for name, labels := range map[string]any{
		"a number in the list": []any{"team:platform", 5},
		"not a list":           "team:platform",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := transformLabeled(labeledStacks(labels))
			require.ErrorIs(t, err, errUtils.ErrSpaceliftInvalidLabels)
			assert.Contains(t, err.Error(), "component 'app' in stack 'dev'")
		})
	}
}

func TestExplicitSpaceliftLabels(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		settings map[string]any
		want     []string
		wantErr  bool
	}{
		"no labels":     {settings: map[string]any{}, want: nil},
		"null labels":   {settings: map[string]any{"labels": nil}, want: nil},
		"strings":       {settings: map[string]any{"labels": []any{"a", "b"}}, want: []string{"a", "b"}},
		"typed strings": {settings: map[string]any{"labels": []string{"a"}}, want: []string{"a"}},
		"unevaluated": {
			settings: map[string]any{"labels": []any{yamlsource.Unevaluated{Tag: "!env", Arg: "X"}}},
			want:     []string{"!env X"},
		},
		"a map in a list": {settings: map[string]any{"labels": []any{map[string]any{}}}, wantErr: true},
		"a map":           {settings: map[string]any{"labels": map[string]any{}}, wantErr: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := explicitSpaceliftLabels(test.settings)
			if test.wantErr {
				require.ErrorIs(t, err, errUtils.ErrSpaceliftInvalidLabels)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestTransformStackConfigToSpaceliftStacksDeduplicatesLabelsAsTheyRead(t *testing.T) {
	// An authored '!env X' label and the same function, as the pipeline's transport or as an
	// unevaluated value, read the same in the result, so they are one label.
	transported := (yamlsource.Source{Tag: "!env", Argument: "X"}).Encode()
	for name, labels := range map[string]any{
		"transported":       []any{"!env X", transported},
		"unevaluated":       []any{"!env X", yamlsource.Unevaluated{Tag: "!env", Arg: "X"}},
		"typed transported": []string{"!env X", transported},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := transformLabeled(labeledStacks(labels))
			require.NoError(t, err)
			stack, ok := result["dev-app"].(map[string]any)
			require.True(t, ok)
			got, ok := stack["labels"].([]string)
			require.True(t, ok)
			count := 0
			for _, label := range got {
				if label == "!env X" {
					count++
				}
			}
			assert.Equal(t, 1, count, "labels: %v", got)
		})
	}
}
