package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// A lookup miss keeps its message and matches ErrInvalidComponent; other errors do not.
func TestComponentLookupMissError(t *testing.T) {
	err := error(componentLookupMissError{msg: "no config found for the component 'vpc'"})
	assert.EqualError(t, err, "no config found for the component 'vpc'")
	assert.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	assert.NotErrorIs(t, err, errUtils.ErrInvalidStack)
	assert.NotErrorIs(t, errors.New("render failed"), errUtils.ErrInvalidComponent)
}

// Live template functions fail only in a static render.
func TestAtmosFuncs_RequireLive(t *testing.T) {
	assert.NoError(t, AtmosFuncs{}.requireLive("atmos.Component"))
	assert.NoError(t, AtmosFuncs{configAndStacksInfo: &schema.ConfigAndStacksInfo{}}.requireLive("atmos.Component"))

	f := AtmosFuncs{configAndStacksInfo: &schema.ConfigAndStacksInfo{StaticTemplatesOnly: true}}
	for _, name := range []string{"atmos.Component", "atmos.Store", "atmos.GomplateDatasource", "atmos.Resolve"} {
		require.ErrorIs(t, f.requireLive(name), errUtils.ErrLiveTemplateFunctionStatic, name)
	}
	_, err := f.Component("producer", "dev")
	require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
}
