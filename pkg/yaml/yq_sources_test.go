package yaml

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Compile-time sentinel: the tests build sources through these fields.
var _ = yamlsource.Source{Tag: "!env", Argument: "X", File: "f", Line: 1, Column: 1, Sequence: true}

// queryTestData is a component section as the stack processor returns it with functions not
// evaluated: an explicit tag is carried as a source, an authored quoted string is a plain string.
func queryTestData() map[string]any {
	return map[string]any{
		"vars": map[string]any{
			"stage":  "dev",
			"tagged": yamlsource.Source{Tag: "!env", Argument: "TAGCHECK_VAR", File: "/stacks/dev.yaml", Line: 7, Column: 17}.Encode(),
			"quoted": "!env TAGCHECK_VAR",
			"labels": yamlsource.Source{Tag: "!ci.labels", Argument: `["a", "b c"]`, Sequence: true}.Encode(),
			"bare":   yamlsource.Source{Tag: "!repo-root"}.Encode(),
		},
	}
}

func TestEvaluateYqExpressionWithSourcesKeepsTagsForYAMLOutput(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	result, err := EvaluateYqExpressionWithSources(atmosConfig, queryTestData(), ".vars")
	require.NoError(t, err)

	out, err := u.ConvertToYAML(result)
	require.NoError(t, err)
	assert.Equal(t, "bare: !repo-root \"\"\n"+
		"labels: !ci.labels [\"a\", \"b c\"]\n"+
		"quoted: '!env TAGCHECK_VAR'\n"+
		"stage: dev\n"+
		"tagged: !env \"TAGCHECK_VAR\"\n", out)

	// The result carries sources like an unqueried section, so JSON output shows their expressions.
	vars, ok := result.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "!env TAGCHECK_VAR", yamlsource.Expression(vars["tagged"].(string)))
	_, isSource := yamlsource.Decode(vars["tagged"].(string))
	assert.True(t, isSource, "an explicit tag stays a source")
	_, isSource = yamlsource.Decode(vars["quoted"].(string))
	assert.False(t, isSource, "an authored quoted string stays a plain string")
	assert.Equal(t, "!env TAGCHECK_VAR", vars["quoted"])

	jsonOut, err := u.ConvertToJSON(result)
	require.NoError(t, err)
	assert.Contains(t, jsonOut, `"tagged": "!env TAGCHECK_VAR"`)
	assert.NotContains(t, jsonOut, "atmos-yaml-source")
}

func TestEvaluateYqExpressionWithSourcesScalarAndUnchangedValues(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	tagged, err := EvaluateYqExpressionWithSources(atmosConfig, queryTestData(), ".vars.tagged")
	require.NoError(t, err)
	source, ok := yamlsource.Decode(tagged.(string))
	require.True(t, ok, "a scalar query of a tag returns the source")
	assert.Equal(t, "!env", source.Tag)
	assert.Equal(t, "TAGCHECK_VAR", source.Argument)

	quoted, err := EvaluateYqExpressionWithSources(atmosConfig, queryTestData(), ".vars.quoted")
	require.NoError(t, err)
	assert.Equal(t, "!env TAGCHECK_VAR", quoted)

	stage, err := EvaluateYqExpressionWithSources(atmosConfig, queryTestData(), ".vars.stage")
	require.NoError(t, err)
	assert.Equal(t, "dev", stage)

	// Without sources, the result is the same as EvaluateYqExpression's.
	plain := map[string]any{"a": map[string]any{"b": []any{1, "x:", "#c"}, "d": ""}}
	for _, query := range []string{".a", ".a.b", ".a.b[1]", ".a.d", ".a.b | length"} {
		want, err := u.EvaluateYqExpression(atmosConfig, plain, query)
		require.NoError(t, err)
		got, err := EvaluateYqExpressionWithSources(atmosConfig, plain, query)
		require.NoError(t, err)
		assert.Equal(t, want, got, query)
	}
}

func TestEvaluateYqExpressionStillShowsExpressions(t *testing.T) {
	// EvaluateYqExpression serves YAML functions, stores and filters, which expect the readable
	// expression. Its result must not change.
	result, err := u.EvaluateYqExpression(&schema.AtmosConfiguration{}, queryTestData(), ".vars.tagged")
	require.NoError(t, err)
	assert.Equal(t, "!env TAGCHECK_VAR", result)
}

func TestEvaluateYqExpressionWithSourcesErrors(t *testing.T) {
	_, err := EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, queryTestData(), ".vars | invalid(")
	require.Error(t, err)

	// A YAML function tag that the query itself sets on a mapping is not a source; it is reported.
	_, err = EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, queryTestData(), `.vars tag = "!env"`)
	require.ErrorIs(t, err, errUtils.ErrUnsupportedYamlTag)

	// The same tag on a nested mapping is reported too.
	_, err = EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, queryTestData(), `{"outer": (.vars | . tag = "!env")}`)
	require.ErrorIs(t, err, errUtils.ErrUnsupportedYamlTag)
}

func TestEvaluateYqExpressionWithSourcesShowsEmbeddedSources(t *testing.T) {
	source := yamlsource.Source{Tag: "!env", Argument: "TAGCHECK_VAR", File: "/stacks/dev.yaml", Line: 7}.Encode()
	data := map[string]any{"vars": map[string]any{"embedded": "prefix-" + source, "tagged": source}}

	result, err := EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, data, ".vars")
	require.NoError(t, err)

	out, err := u.ConvertToYAML(result)
	require.NoError(t, err)
	assert.Equal(t, "embedded: prefix-!env TAGCHECK_VAR\ntagged: !env \"TAGCHECK_VAR\"\n", out)
	assert.NotContains(t, out, "atmos-yaml-source")
}

func TestEvaluateYqExpressionWithSourcesKeepsAnchors(t *testing.T) {
	// A query can anchor a tagged value and alias it; the alias must still resolve.
	result, err := EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, queryTestData(),
		`.vars | .tagged anchor = "x" | .copy = "" | .copy alias = "x" | {"tagged": .tagged, "copy": .copy}`)
	require.NoError(t, err)

	vars, ok := result.(map[string]any)
	require.True(t, ok)
	for _, key := range []string{"tagged", "copy"} {
		source, isSource := yamlsource.Decode(vars[key].(string))
		require.True(t, isSource, key)
		assert.Equal(t, "!env", source.Tag, key)
		assert.Equal(t, "TAGCHECK_VAR", source.Argument, key)
	}
}

// TestEvaluateYqExpressionWithSourcesMultipleResults verifies that a describe --query producing
// several results returns them as a list instead of folding them into one string.
func TestEvaluateYqExpressionWithSourcesMultipleResults(t *testing.T) {
	data := []any{
		map[string]any{"component": "network", "stack": "dev"},
		map[string]any{"component": "queue", "stack": "prod"},
	}

	got, err := EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, data, ".[].component")
	require.NoError(t, err)
	assert.Equal(t, []any{"network", "queue"}, got)

	single, err := EvaluateYqExpressionWithSources(&schema.AtmosConfiguration{}, data, ".[0].component")
	require.NoError(t, err)
	assert.Equal(t, "network", single)
}
