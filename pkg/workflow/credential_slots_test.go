package workflow

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
)

// uncomparableManager is an auth manager value that cannot be a map key.
type uncomparableManager struct {
	authTypes.AuthManager
	_ []int
}

// valueManager is a comparable auth manager value; as a map key it panics when its field holds an
// unhashable value.
type valueManager struct {
	authTypes.AuthManager
	extra any
}

// TestSlotKey checks that each pointer manager gets its own slot key and that every other manager
// (or none) shares the fallback slot, so distinct non-pointer managers may wait on each other but a
// lookup never panics.
func TestSlotKey(t *testing.T) {
	ctrl := gomock.NewController(t)
	first := authTypes.NewMockAuthManager(ctrl)
	second := authTypes.NewMockAuthManager(ctrl)

	// Map keys compare by identity, not deep equality.
	assert.True(t, slotKey(first) == slotKey(first), "one manager keeps one slot")
	assert.True(t, slotKey(first) != slotKey(second), "each manager has its own slot")
	assert.Equal(t, sharedSlotKey{}, slotKey(uncomparableManager{AuthManager: first}))
	assert.Equal(t, sharedSlotKey{}, slotKey(nil))

	unhashable := valueManager{AuthManager: first, extra: []int{1}}
	assert.Equal(t, sharedSlotKey{}, slotKey(unhashable))
	assert.NotPanics(t, func() {
		release, err := credentialSlots.acquire(t.Context(), unhashable)
		require.NoError(t, err)
		release()
	})
}
