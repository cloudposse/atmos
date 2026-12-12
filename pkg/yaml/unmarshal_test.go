package yaml

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const unmarshalTaggedYAML = "region: !env AWS_REGION\nquoted: \"!env QUOTED\"\n"

func TestUnmarshalWithSourcesKeepsTagIdentity(t *testing.T) {
	got, err := UnmarshalWithSources[map[string]any](unmarshalTaggedYAML)
	require.NoError(t, err)

	source, ok := yamlsource.Decode(got["region"].(string))
	require.True(t, ok, "the pipeline variant keeps the source transport")
	assert.Equal(t, "!env", source.Tag)
	assert.Equal(t, "AWS_REGION", source.Argument)
	assert.Equal(t, "!env QUOTED", got["quoted"], "an authored string is never a source")

	// The public decoder never returns the transport.
	public, err := u.UnmarshalYAML[map[string]any](unmarshalTaggedYAML)
	require.NoError(t, err)
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}, public["region"])
}
