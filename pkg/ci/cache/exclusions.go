package cache

import (
	"path/filepath"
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
// proxy certificate directory at its configured location
// (components.terraform.cache.location) when that directory lies under root
// and is not already covered by the default terraform/registry/tls entry.
// The default entry is always kept so archives saved before the location was
// moved are still filtered on restore.
func ExcludedPaths(atmosConfig *schema.AtmosConfiguration, root string) []string {
	defer perf.Track(atmosConfig, "cache.ExcludedPaths")()

	excludes := DefaultExcludedPaths()
	rel, ok := registryTLSDirUnder(atmosConfig, root)
	if !ok || isUnderPrefix(rel, excludes) {
		return excludes
	}
	return append(excludes, rel)
}

// registryTLSDirUnder returns the registry cache proxy certificate directory
// relative to root (with forward slashes) when a location is configured and
// the directory lies under root. The default location needs no extra entry:
// it is the terraform/registry/tls default exclusion.
func registryTLSDirUnder(atmosConfig *schema.AtmosConfiguration, root string) (string, bool) {
	if atmosConfig == nil || atmosConfig.Components.Terraform.Cache == nil {
		return "", false
	}
	location := atmosConfig.Components.Terraform.Cache.Location
	if location == "" || root == "" {
		return "", false
	}

	registryRoot, err := tfcachepaths.RegistryRoot(location)
	if err != nil {
		log.Debug("CI cache: could not resolve the Terraform registry cache location", "location", location, "error", err)
		return "", false
	}
	tlsDir, err := filepath.Abs(tfcachepaths.TLSDir(registryRoot))
	if err != nil {
		return "", false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}

	rel, err := filepath.Rel(absRoot, tlsDir)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
