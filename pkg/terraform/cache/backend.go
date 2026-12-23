package cache

import (
	"fmt"
	"os"
	"path/filepath"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/cache/cachepaths"
	"github.com/cloudposse/atmos/pkg/xdg"
)

// layoutDirs are the top-level directories ensured under the cache root.
var layoutDirs = []string{"providers", "modules", "metadata", "objects", "locks"}

// resolveRoot resolves the cache root: the configured location, else the XDG cache
// directory under terraform/registry, which is created when missing. The location
// rules live in cachepaths.RegistryRoot so the CI cache resolves the same root.
func resolveRoot(cfg *schema.TerraformCacheConfig) (string, error) {
	defer perf.Track(nil, "tfcache.resolveRoot")()

	root, err := cachepaths.RegistryRoot(cfg.Location)
	if err != nil {
		return "", fmt.Errorf("%w: expanding cache location: %w", errUtils.ErrInvalidConfig, err)
	}
	if cfg.Location != "" {
		return root, nil
	}

	if err := os.MkdirAll(root, xdg.DefaultCacheDirPerm); err != nil {
		return "", fmt.Errorf("%w: resolving cache root: %w", errUtils.ErrInvalidConfig, err)
	}
	return root, nil
}

// ensureLayout creates the cache root and its standard subdirectories.
func ensureLayout(root string) error {
	defer perf.Track(nil, "tfcache.ensureLayout")()

	for _, dir := range layoutDirs {
		if err := os.MkdirAll(filepath.Join(root, dir), xdg.DefaultCacheDirPerm); err != nil {
			return fmt.Errorf("%w: creating cache layout %q: %w", errUtils.ErrInvalidConfig, dir, err)
		}
	}
	return nil
}
