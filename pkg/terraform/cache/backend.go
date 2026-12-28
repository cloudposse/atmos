package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/cache/cachepaths"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/xdg"
)

// layoutDirs are the top-level directories ensured under the cache root.
var layoutDirs = []string{"providers", "modules", "metadata", "objects", "locks"}

// layoutDirPerm limits the cache layout directories to the owning user. Module sources
// can come from private repositories, so cached content is not shared with other users.
const layoutDirPerm = 0o700

// otherUsersPerm are the permission bits that give users other than the owner access.
const otherUsersPerm = 0o077

// chmodLayoutDir narrows a layout directory. Tests replace it to simulate a directory owned by another user.
var chmodLayoutDir = os.Chmod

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

// ensureLayout creates the cache root and its standard subdirectories with owner-only
// permissions. Directories created by earlier versions with wider permissions are
// narrowed too. When that is not possible and other users still have access, for example because
// the directory belongs to another user, a warning is shown and the run continues.
func ensureLayout(root string) error {
	defer perf.Track(nil, "tfcache.ensureLayout")()

	var shared []string
	for _, dir := range layoutDirs {
		path := filepath.Join(root, dir)
		if err := os.MkdirAll(path, layoutDirPerm); err != nil {
			return fmt.Errorf("%w: creating cache layout %q: %w", errUtils.ErrInvalidConfig, dir, err)
		}
		if err := narrowLayoutDir(path); err != nil {
			log.Debug("Could not narrow Terraform registry cache directory permissions", "path", path, "error", err)
			if !ownerOnly(path) {
				shared = append(shared, dir)
			}
		}
	}
	if len(shared) > 0 {
		ui.Warning(sharedLayoutMessage(root, shared))
	}
	return nil
}

// narrowLayoutDir gives only the owner access to the layout directory at path. A symlink is left as it
// is: its target can be a directory outside the cache that others use.
func narrowLayoutDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", errUtils.ErrInvalidConfig, path)
	}
	return chmodLayoutDir(path, layoutDirPerm)
}

// ownerOnly reports whether only the owner of the directory at path has access to it. Windows does not
// report access in the permission bits, so it counts as owner-only there.
func ownerOnly(path string) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().Perm()&otherUsersPerm == 0
}

// sharedLayoutMessage tells the user which layout directories under root other users can still access.
func sharedLayoutMessage(root string, dirs []string) string {
	return fmt.Sprintf("Other users may have access to the Terraform registry cache in %s: the permissions of %s could not be changed. "+
		"Set components.terraform.cache.location to a directory you own, and delete the files cached in the old location if they are private.",
		root, strings.Join(dirs, ", "))
}
