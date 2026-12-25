package workflow

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
)

// uncomparableManager is an auth manager value that cannot be a map key.
type uncomparableManager struct {
	authTypes.AuthManager
	_ []int
}

// TestSlotKey checks that each comparable manager gets its own slot key and that a manager which
// cannot be a map key (or none) shares one slot instead of panicking.
func TestSlotKey(t *testing.T) {
	ctrl := gomock.NewController(t)
	first := authTypes.NewMockAuthManager(ctrl)
	second := authTypes.NewMockAuthManager(ctrl)

	// Map keys compare by identity, not deep equality.
	assert.True(t, slotKey(first) == slotKey(first), "one manager keeps one slot")
	assert.True(t, slotKey(first) != slotKey(second), "each manager has its own slot")
	assert.Equal(t, sharedSlotKey{}, slotKey(uncomparableManager{AuthManager: first}))
	assert.Equal(t, sharedSlotKey{}, slotKey(nil))
}
