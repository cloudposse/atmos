package utils

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
)

// Regression tests for #3833: UnmarshalYAML is called by programs that embed Atmos and must
// return unevaluated YAML functions without the internal source transport, as
// yamlsource.Unevaluated values, while the internal pipeline keeps sources.

const taggedYAML = `vpc_id: !terraform.output vpc vpc_id
region: !env AWS_REGION
root: !repo-root
quoted: "!env QUOTED"
list:
  - !store ssm /path key
  - plain
`

func TestUnmarshalYAMLReturnsUnevaluatedFunctions(t *testing.T) {
	got, err := UnmarshalYAML[map[string]any](taggedYAML)
	require.NoError(t, err)

	assert.Equal(t, yamlsource.Unevaluated{Tag: "!terraform.output", Arg: "vpc vpc_id"}, got["vpc_id"])
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}, got["region"])
	assert.Equal(t, "!env QUOTED", got["quoted"], "an authored string is unchanged")
	assert.Equal(t, []any{yamlsource.Unevaluated{Tag: "!store", Arg: "ssm /path key"}, "plain"}, got["list"])
	for key, value := range got {
		assert.False(t, yamlsource.Contains(toString(value)), "key %q still holds a source", key)
	}
}

func TestUnmarshalYAMLRoundTripsUnevaluatedFunctions(t *testing.T) {
	// The YAML of a public result reads back as the same result.
	got, err := UnmarshalYAML[map[string]any](taggedYAML)
	require.NoError(t, err)
	encoded, err := ConvertToYAML(got)
	require.NoError(t, err)
	assert.Contains(t, encoded, `region: !env "AWS_REGION"`)
	again, err := UnmarshalYAML[map[string]any](encoded)
	require.NoError(t, err)
	assert.Equal(t, got, again)
}

func TestUnmarshalYAMLWithSourcesKeepsTagIdentity(t *testing.T) {
	got, err := UnmarshalYAMLWithSources[map[string]any](taggedYAML)
	require.NoError(t, err)

	source, ok := yamlsource.Decode(got["region"].(string))
	require.True(t, ok, "the pipeline variant keeps the source transport")
	assert.Equal(t, "!env", source.Tag)
	assert.Equal(t, "AWS_REGION", source.Argument)
	assert.Equal(t, "!env QUOTED", got["quoted"], "an authored string is never a source")
}

func TestUnmarshalYAMLTypedAndScalarTargets(t *testing.T) {
	// A string target cannot hold an Unevaluated value: it holds the readable text.
	typed, err := UnmarshalYAML[map[string]string]("region: !env AWS_REGION\n")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"region": "!env AWS_REGION"}, typed)

	type target struct {
		Region string `yaml:"region"`
	}
	structured, err := UnmarshalYAML[target]("region: !env AWS_REGION\n")
	require.NoError(t, err)
	assert.Equal(t, "!env AWS_REGION", structured.Region)

	nothing, err := UnmarshalYAML[any]("null\n")
	require.NoError(t, err)
	assert.Nil(t, nothing)

	_, err = UnmarshalYAML[map[string]any]("a: [unclosed")
	require.Error(t, err)
}

func toString(value any) string {
	text, _ := value.(string)
	if list, ok := value.([]any); ok {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	}
	return text
}
