package hooks

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// TestStoreCommand_ReportsWrites verifies that a hook write is reported to store write
// observers, so cached reads of the written store are dropped.
func TestStoreCommand_ReportsWrites(t *testing.T) {
	mockStore := NewMockStore()
	// Observers are process-wide and never unregistered, so other tests in this package
	// that write to stores (possibly in parallel) also call this one: guard the slice.
	var (
		mu      sync.Mutex
		written []store.Store
	)
	store.OnWrite(func(backend store.Store) {
		mu.Lock()
		defer mu.Unlock()
		written = append(written, backend)
	})

	cmd := &StoreCommand{
		Name:        "store",
		atmosConfig: &schema.AtmosConfiguration{Stores: store.StoreRegistry{"test-store": mockStore}},
		info:        &schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", Stack: "dev"},
	}
	require.NoError(t, cmd.storeOutput(&Hook{Name: "test-store"}, "vpc_id", ".vpc_id", "vpc-123"))

	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, written, store.Store(mockStore))
}
