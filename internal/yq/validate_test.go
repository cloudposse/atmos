package yq

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateExpression(t *testing.T) {
	assert.NoError(t, ValidateExpression("select(.locked == true)"))
	assert.NoError(t, ValidateExpression(".a.b"))
	assert.Error(t, ValidateExpression("select("))
}
