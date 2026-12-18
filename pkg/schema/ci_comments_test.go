package schema

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCICommentsConfigValidate(t *testing.T) {
	for _, behavior := range []string{"", "create", "update", "upsert"} {
		t.Run("valid "+behavior, func(t *testing.T) {
			require.NoError(t, CICommentsConfig{Behavior: behavior}.Validate())
		})
	}
	for _, behavior := range []string{"upsret", "Upsert", "replace"} {
		t.Run("invalid "+behavior, func(t *testing.T) {
			err := CICommentsConfig{Behavior: behavior}.Validate()
			require.ErrorIs(t, err, ErrInvalidCICommentsBehavior)
			require.ErrorContains(t, err, behavior)
		})
	}
}
