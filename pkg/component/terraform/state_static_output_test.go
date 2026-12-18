package terraform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestStaticTerraformStateOutput_MissingKeyIsManifestDefect pins that a `static` remote-state
// backend without the requested output is tagged ErrStaticRemoteStateOutputMissing (a manifest
// typo), never ErrTerraformOutputNotFound or ErrTerraformStateInaccessible, so no error mode
// degrades it.
func TestStaticTerraformStateOutput_MissingKeyIsManifestDefect(t *testing.T) {
	lookup := &TerraformStateLookup{YamlFunc: "!terraform.state vpc dev vpc_idd", Stack: "dev", Component: "vpc", Output: "vpc_idd"}

	result, err := staticTerraformStateOutput(&schema.AtmosConfiguration{}, lookup, map[string]any{"vpc_id": "vpc-123"})

	require.Error(t, err)
	assert.Nil(t, result)
	assert.ErrorIs(t, err, errUtils.ErrReadTerraformState)
	assert.ErrorIs(t, err, errUtils.ErrStaticRemoteStateOutputMissing)
	assert.NotErrorIs(t, err, errUtils.ErrTerraformOutputNotFound)
	assert.NotErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.Contains(t, err.Error(), "vpc_idd")
}

func TestStaticTerraformStateOutput_DeclaredKey(t *testing.T) {
	lookup := &TerraformStateLookup{YamlFunc: "!terraform.state vpc dev vpc_id", Stack: "dev", Component: "vpc", Output: "vpc_id"}

	result, err := staticTerraformStateOutput(&schema.AtmosConfiguration{}, lookup, map[string]any{"vpc_id": "vpc-123"})

	require.NoError(t, err)
	assert.Equal(t, "vpc-123", result)
}
