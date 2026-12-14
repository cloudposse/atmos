package lockfile

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// RequireSelectedArtifacts reports an error when a non-empty component selection matches no
// artifact recorded in lock. An empty selection means "every artifact" and always passes. Commands
// that act on a selected subset of the lock (`vendor clean`, `vendor verify`) use it so that a
// selector naming only components that were never vendored fails instead of silently doing nothing.
func RequireSelectedArtifacts(lock *LockFile, components []string) error {
	defer perf.Track(nil, "lockfile.RequireSelectedArtifacts")()

	if len(components) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(components))
	for _, component := range components {
		wanted[component] = true
	}
	if lock != nil {
		for id := range lock.Artifacts {
			if wanted[lock.Artifacts[id].Name] {
				return nil
			}
		}
	}
	names := strings.Join(components, ", ")
	return errUtils.Build(fmt.Errorf("%w: %s", errUtils.ErrVendorSelectorNoLockMatch, names)).
		WithExplanation("No components matched the given selector.").
		WithHintf("The vendor lock file has no entry for: %s. Run `atmos vendor pull` for them first, or check the selector.", names).
		Err()
}
