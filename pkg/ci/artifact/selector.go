package artifact

import (
	"context"
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// EnvironmentChecker determines whether a storage backend is available
// in the current environment (e.g., AWS credentials present, GitHub token set).
type EnvironmentChecker interface {
	// IsAvailable returns true if the backend can be used in the current environment.
	IsAvailable(ctx context.Context) bool
}

// SelectStore selects the first available backend from the priority list,
// or uses the explicit storeName override if provided.
// Returns the store name and configured Store, or an error if none is available.
func SelectStore(
	ctx context.Context,
	priority []string,
	stores map[string]StoreOptions,
	checkers map[string]EnvironmentChecker,
	storeName string,
	atmosConfig *schema.AtmosConfiguration,
) (Store, error) {
	defer perf.Track(atmosConfig, "artifact.SelectStore")()

	name, err := SelectStoreName(ctx, priority, stores, checkers, storeName)
	if err != nil {
		return nil, err
	}

	opts := stores[name]
	opts.AtmosConfig = atmosConfig
	return NewStore(opts)
}

// SelectStoreName returns the name of the store SelectStore would construct: the
// explicit storeName override if provided, otherwise the first priority entry that
// is configured and whose environment checker (if any) reports it available.
// Callers that need the selected store's options (not only the Store) use this.
func SelectStoreName(
	ctx context.Context,
	priority []string,
	stores map[string]StoreOptions,
	checkers map[string]EnvironmentChecker,
	storeName string,
) (string, error) {
	defer perf.Track(nil, "artifact.SelectStoreName")()

	// Explicit override: use the named store directly.
	if storeName != "" {
		if _, ok := stores[storeName]; !ok {
			return "", fmt.Errorf("%w: store %q not configured", errUtils.ErrArtifactStoreNotFound, storeName)
		}
		return storeName, nil
	}

	// Priority-based selection: try each backend in order.
	for _, name := range priority {
		// Check if the backend is available via its environment checker.
		if checker, ok := checkers[name]; ok {
			if !checker.IsAvailable(ctx) {
				continue
			}
		}

		if _, ok := stores[name]; !ok {
			continue
		}
		return name, nil
	}

	return "", fmt.Errorf("%w: no available artifact store found in priority list %v", errUtils.ErrArtifactStoreNotFound, priority)
}
