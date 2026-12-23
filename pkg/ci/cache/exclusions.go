package cache

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/auth/cachepaths"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	tfcachepaths "github.com/cloudposse/atmos/pkg/terraform/cache/cachepaths"
)

// DefaultExcludedPaths returns the root-relative subpaths excluded from the
// CI cache by default, regardless of ci.cache.paths. Each entry lives under
// the same XDG cache root (~/.cache/atmos) that ci.cache archives by default
// and holds machine-local material that must not travel between runs:
//
//   - The well-known Atmos auth cache directories, which persist real session
//     material (tokens, refresh tokens, client secrets) or provisioned
//     identity/role metadata to disk.
//   - The Terraform registry cache proxy certificate directory
//     (terraform/registry/tls), which holds the private key of a certificate
//     the local OS may trust. The rest of terraform/registry (cached provider
//     and module artifacts) is still cached.
//
// Caching the whole root by default is intentional (it lets vendoring caches,
// remote stack-import clones, and plugin caches inherit caching for free), but
// that means these directories need an explicit, unconditional carve-out
// rather than relying on every ci.cache.paths configuration to know to avoid
// them.
//
// The auth list itself is owned by pkg/auth/cachepaths, not this package: each
// auth subdirectory self-registers there next to the constant that defines
// it (see that package's doc for what's deliberately excluded and why).
// The Terraform registry cache directory names are owned by
// pkg/terraform/cache/cachepaths. This package only depends on those
// lightweight leaf packages, not on the auth provider packages themselves
// (pkg/auth/providers/aws, .../azure, etc.) or the registry cache, which pull
// in heavyweight, provider-specific transitive dependencies (AWS SDK, MSAL,
// Azure SDK) that this generic cache-archiving package — which runs on every
// Atmos invocation's startup path (auto-restore/save hooks) — has no other
// reason to depend on.
//
// When components.terraform.cache.location moves the registry cache, the
// certificate directory moves with it; ExcludedPaths adds that location on
// top of this list.
//
// Exported so cmd/ci/cache (the `atmos ci cache paths` command, which feeds
// the native actions/cache action instead of Atmos's own backend) can render
// the same exclusions.
func DefaultExcludedPaths() []string {
	defer perf.Track(nil, "cache.DefaultExcludedPaths")()

	return append(cachepaths.All(), tfcachepaths.TLSSubdir)
}

// ExcludedPaths returns the root-relative subpaths excluded from a CI cache
// archived at root: DefaultExcludedPaths, plus the Terraform registry cache
// proxy certificate directory as it lies under root. That directory is
// resolved from components.terraform.cache.location (or the default XDG
// location) and added both as written and with symlinks resolved, since the
// archive walk can reach it through either path. The default
// terraform/registry/tls entry is always kept so archives saved with the
// default layout are still filtered on restore.
func ExcludedPaths(atmosConfig *schema.AtmosConfiguration, root string) []string {
	defer perf.Track(atmosConfig, "cache.ExcludedPaths")()

	excludes := DefaultExcludedPaths()
	for _, rel := range registryTLSDirsUnder(atmosConfig, root) {
		if !isUnderPrefix(rel, excludes) {
			excludes = append(excludes, rel)
		}
	}
	return excludes
}

// registryTLSDirsUnder returns the registry cache proxy certificate directory
// relative to root (with forward slashes), as written and with symlinks
// resolved, for each form that lies under root.
func registryTLSDirsUnder(atmosConfig *schema.AtmosConfiguration, root string) []string {
	if root == "" {
		return nil
	}
	location := ""
	if atmosConfig != nil && atmosConfig.Components.Terraform.Cache != nil {
		location = atmosConfig.Components.Terraform.Cache.Location
	}
	registryRoot, err := tfcachepaths.RegistryRoot(location)
	if err != nil {
		log.Debug("CI cache: could not resolve the Terraform registry cache location", "location", location, "error", err)
		return nil
	}
	tlsDir := tfcachepaths.TLSDir(registryRoot)

	var rels []string
	if rel, ok := relativeBelow(root, tlsDir); ok {
		rels = append(rels, rel)
	}
	if rel, ok := relativeBelow(resolveExisting(root), resolveExisting(tlsDir)); ok && !slices.Contains(rels, rel) {
		rels = append(rels, rel)
	}
	return rels
}

// resolveExisting returns p made absolute with symlinks resolved in its longest
// existing leading part; the rest is appended unchanged. It returns p when it
// cannot be made absolute.
func resolveExisting(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	current, rest := abs, ""
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return abs
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

// relativeBelow returns path relative to root, in slash form, when path lies strictly
// below root.
func relativeBelow(root, path string) (string, bool) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}

	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
