package hooks

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// TestStoreCommand_ReportsWrites verifies that a hook write is reported to store write
// observers, so cached reads of the written store are dropped.
func TestStoreCommand_ReportsWrites(t *testing.T) {
	mockStore := NewMockStore()
	var written []store.Store
	store.OnWrite(func(backend store.Store) { written = append(written, backend) })

	cmd := &StoreCommand{
		Name:        "store",
		atmosConfig: &schema.AtmosConfiguration{Stores: store.StoreRegistry{"test-store": mockStore}},
		info:        &schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", Stack: "dev"},
	}
	require.NoError(t, cmd.storeOutput(&Hook{Name: "test-store"}, "vpc_id", ".vpc_id", "vpc-123"))

	require.Contains(t, written, store.Store(mockStore))
}
