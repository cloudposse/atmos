package component

import (
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestValidateComponentKinds(t *testing.T) {
	known := []string{"terraform", "example"}
	declared := map[string]any{"example": nil, "terraform": nil}
	require.NoError(t, ValidateComponentKinds("dev", declared, known))
	declared["zz"], declared["bad"] = nil, nil
	err := ValidateComponentKinds("dev", declared, known)
	require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	require.ErrorContains(t, err, `"bad" in stack "dev"`)
}
