package yq

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	yaml "gopkg.in/yaml.v3"
)

func yamlDecoding(resultsAsList bool) Decoding {
	return Decoding{
		Unmarshal: func(text string) (any, error) {
			var v any
			err := yaml.Unmarshal([]byte(text), &v)
			return v, err
		},
		ResultsAsList: resultsAsList,
	}
}

const multiResultData = "- component: network\n  stack: dev\n- component: queue\n  stack: prod\n"

// TestEvaluateResultsAsList verifies that, with ResultsAsList, an expression producing several
// results is returned as a list of those results instead of one folded string.
func TestEvaluateResultsAsList(t *testing.T) {
	tests := []struct {
		name string
		expr string
		want any
	}{
		{name: "iterated scalars", expr: ".[].component", want: []any{"network", "queue"}},
		{name: "iterated maps", expr: ".[] | {\"c\": .component}", want: []any{map[string]any{"c": "network"}, map[string]any{"c": "queue"}}},
		{name: "comma operator", expr: ".[0].component, .[1].stack", want: []any{"network", "prod"}},
		{name: "single result stays a scalar", expr: ".[0].component", want: "network"},
		{name: "wrapped list is unchanged", expr: "[.[].component]", want: []any{"network", "queue"}},
		{name: "no results is nil", expr: ".[] | select(.component == \"missing\")", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Evaluate(nil, multiResultData, tt.expr, yamlDecoding(true))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestEvaluateResultsAsListAcrossDocuments verifies results from several input documents are
// all kept, not only the first document's.
func TestEvaluateResultsAsListAcrossDocuments(t *testing.T) {
	got, err := Evaluate(nil, "a: 1\n---\na: 2\n", ".a", yamlDecoding(true))
	require.NoError(t, err)
	assert.Equal(t, []any{1, 2}, got)
}

// TestEvaluateResultsAsListInvalidExpression verifies parse errors are still reported.
func TestEvaluateResultsAsListInvalidExpression(t *testing.T) {
	_, err := Evaluate(nil, "a: 1\n", ".a |||", yamlDecoding(true))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to evaluate YQ expression")
}

// TestEvaluateWithoutResultsAsListKeepsPrintedResults verifies the default keeps printing
// several results one after another, as YAML functions that run queries rely on.
func TestEvaluateWithoutResultsAsListKeepsPrintedResults(t *testing.T) {
	got, err := Evaluate(nil, multiResultData, ".[].component", yamlDecoding(false))
	require.NoError(t, err)
	assert.Equal(t, "network queue", got)

	text, err := EvaluateToYAML(nil, "a: 1\nb: 2\n", ".a, .b")
	require.NoError(t, err)
	assert.Equal(t, "1\n2\n", text)
}
