package yaml

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Compile-time sentinel: the tests build sources through these fields.
var _ = yamlsource.Source{Tag: "!env", Argument: "X", File: "f", Line: 1}

// functionExpressionsTestData holds a whole source, a source inside larger text, a source inside a
// tag argument, and an authored quoted string.
func functionExpressionsTestData() map[string]any {
	source := yamlsource.Source{Tag: "!env", Argument: "EXPRESSION_VAR", File: "/stacks/dev.yaml", Line: 7}.Encode()
	return map[string]any{
		"tagged":   source,
		"embedded": "prefix-" + source,
		"list":     []any{"a-" + source, "plain"},
		"nested":   yamlsource.Source{Tag: "!template", Argument: "x-" + source}.Encode(),
		"quoted":   "!env EXPRESSION_VAR",
	}
}

const functionExpressionsTestYAML = "embedded: prefix-!env EXPRESSION_VAR\n" +
	"list:\n  - a-!env EXPRESSION_VAR\n  - plain\n" +
	"nested: !template \"x-!env EXPRESSION_VAR\"\n" +
	"quoted: '!env EXPRESSION_VAR'\n" +
	"tagged: !env \"EXPRESSION_VAR\"\n"

func TestConvertToYAMLWithFunctionExpressions(t *testing.T) {
	out, err := ConvertToYAMLWithFunctionExpressions(functionExpressionsTestData())
	require.NoError(t, err)
	assert.Equal(t, functionExpressionsTestYAML, out)
	assert.NotContains(t, out, "atmos-yaml-source")

	// Sources are never kept, even when the caller's options ask for them.
	out, err = ConvertToYAMLWithFunctionExpressions(functionExpressionsTestData(), u.YAMLOptions{PreserveFunctionSources: true})
	require.NoError(t, err)
	assert.Equal(t, functionExpressionsTestYAML, out)
}

func TestConvertToYAMLKeepsEmbeddedSources(t *testing.T) {
	// Internal template passes parse ConvertToYAML's result again and must keep every source.
	out, err := u.ConvertToYAML(functionExpressionsTestData())
	require.NoError(t, err)
	// They decode with the internal decoder; the public UnmarshalYAML returns Unevaluated values.
	parsed, err := UnmarshalWithSources[map[string]any](out)
	require.NoError(t, err)
	assert.True(t, yamlsource.Embedded(parsed["embedded"].(string)), "the embedded source is kept")
	_, whole := yamlsource.Decode(parsed["tagged"].(string))
	assert.True(t, whole, "the tag is parsed back as a source")
}

func TestYAMLOutputWritesFunctionExpressions(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	highlighted, err := u.GetHighlightedYAML(atmosConfig, functionExpressionsTestData())
	require.NoError(t, err)
	assert.NotContains(t, highlighted, "atmos-yaml-source")

	file := filepath.Join(t.TempDir(), "out.yaml")
	require.NoError(t, u.WriteToFileAsYAML(file, functionExpressionsTestData(), 0o600))
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, functionExpressionsTestYAML, string(content))

	require.NoError(t, u.WriteToFileAsYAMLWithConfig(atmosConfig, file, functionExpressionsTestData(), 0o600))
	content, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, functionExpressionsTestYAML, string(content))

	require.NoError(t, u.PrintAsYAMLToFileDescriptor(atmosConfig, functionExpressionsTestData()))
}
