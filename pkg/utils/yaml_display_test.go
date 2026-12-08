package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel: the tests build sources through these fields.
var _ = yamlsource.Source{Tag: "!env", Argument: "X", File: "f", Line: 1}

// displayTestData holds a whole source, a source inside larger text, a source inside a tag
// argument, and an authored quoted string.
func displayTestData() map[string]any {
	source := yamlsource.Source{Tag: "!env", Argument: "DISPLAY_VAR", File: "/stacks/dev.yaml", Line: 7}.Encode()
	return map[string]any{
		"tagged":   source,
		"embedded": "prefix-" + source,
		"list":     []any{"a-" + source, "plain"},
		"nested":   yamlsource.Source{Tag: "!template", Argument: "x-" + source}.Encode(),
		"quoted":   "!env DISPLAY_VAR",
	}
}

const displayTestYAML = "embedded: prefix-!env DISPLAY_VAR\n" +
	"list:\n  - a-!env DISPLAY_VAR\n  - plain\n" +
	"nested: !template \"x-!env DISPLAY_VAR\"\n" +
	"quoted: '!env DISPLAY_VAR'\n" +
	"tagged: !env \"DISPLAY_VAR\"\n"

func TestConvertToDisplayYAMLShowsEmbeddedSources(t *testing.T) {
	out, err := ConvertToDisplayYAML(displayTestData())
	require.NoError(t, err)
	assert.Equal(t, displayTestYAML, out)
	assert.NotContains(t, out, "atmos-yaml-source")
}

func TestConvertToYAMLKeepsEmbeddedSources(t *testing.T) {
	// Internal template passes parse ConvertToYAML's result again and must keep every source.
	out, err := ConvertToYAML(displayTestData())
	require.NoError(t, err)
	parsed, err := UnmarshalYAML[map[string]any](out)
	require.NoError(t, err)
	assert.True(t, yamlsource.Embedded(parsed["embedded"].(string)), "the embedded source is kept")
	_, whole := yamlsource.Decode(parsed["tagged"].(string))
	assert.True(t, whole, "the tag is parsed back as a source")
}

func TestYAMLOutputShowsEmbeddedSources(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	highlighted, err := GetHighlightedYAML(atmosConfig, displayTestData())
	require.NoError(t, err)
	assert.NotContains(t, highlighted, "atmos-yaml-source")

	dir := t.TempDir()
	file := filepath.Join(dir, "out.yaml")
	require.NoError(t, WriteToFileAsYAML(file, displayTestData(), 0o600))
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, displayTestYAML, string(content))

	require.NoError(t, WriteToFileAsYAMLWithConfig(atmosConfig, file, displayTestData(), 0o600))
	content, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, displayTestYAML, string(content))

	simple, err := convertToYAMLOutput(displayTestData(), YAMLOptions{})
	require.NoError(t, err)
	assert.Equal(t, displayTestYAML, simple)

	require.NoError(t, PrintAsYAMLToFileDescriptor(atmosConfig, displayTestData()))
}
