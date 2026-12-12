package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// hiddenRegion is reachable only through an unexported embedded pointer, whose promoted
// Region field callers can still read.
type hiddenRegion struct {
	Region any `yaml:"region"`
}

// embedsHidden fills its unexported embedded pointer in a custom UnmarshalYAML, after the tag
// walker has turned the function into the transport.
type embedsHidden struct {
	*hiddenRegion
}

func (e *embedsHidden) UnmarshalYAML(node *yaml.Node) error {
	e.hiddenRegion = &hiddenRegion{}
	return node.Decode(e.hiddenRegion)
}

// ExportedRegion is the same shape through an exported embedded pointer, which Public converts.
type ExportedRegion struct {
	Region any `yaml:"region"`
}

type embedsExported struct {
	*ExportedRegion
}

func (e *embedsExported) UnmarshalYAML(node *yaml.Node) error {
	e.ExportedRegion = &ExportedRegion{}
	return node.Decode(e.ExportedRegion)
}

func TestUnmarshalYAMLRejectsFunctionsItCannotConvert(t *testing.T) {
	// Prerequisite: without the public conversion the promoted field holds the transport.
	internal, err := UnmarshalYAMLFromFile[embedsHidden](&schema.AtmosConfiguration{}, "region: !env AWS_REGION\n", "")
	require.NoError(t, err)
	region, ok := internal.Region.(string)
	require.True(t, ok)
	require.True(t, yamlsource.Contains(region), "the internal decoder keeps the transport")

	_, err = UnmarshalYAML[embedsHidden]("region: !env AWS_REGION\n")
	require.ErrorIs(t, err, errUtils.ErrPublicYAMLUnconvertibleFunction)

	// The same type without a function decodes as before.
	plain, err := UnmarshalYAML[embedsHidden]("region: us-east-1\n")
	require.NoError(t, err)
	assert.Equal(t, "us-east-1", plain.Region)

	// An exported embedded pointer is converted, so the function is returned as Unevaluated.
	exported, err := UnmarshalYAML[embedsExported]("region: !env AWS_REGION\n")
	require.NoError(t, err)
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}, exported.Region)
}
