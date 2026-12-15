package yq

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestValidateExpression(t *testing.T) {
	assert.NoError(t, ValidateExpression("select(.locked == true)"))
	assert.NoError(t, ValidateExpression(".a.b"))

	err := ValidateExpression("select(")
	require.ErrorIs(t, err, errUtils.ErrYqEvaluation)
	assert.Contains(t, err.Error(), `"select("`)
}
