package vendor

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// RelativePathAnchorsBehavior is the edition behavior key for the current relative path anchors:
// relative targets against the Atmos base path when `vendor.base_path` locates the manifest, and
// relative local sources in imported manifests against the manifest that declares them.
const RelativePathAnchorsBehavior = "vendor.relative_path_anchors"

// DeclaringFileAnchors reports whether the active edition uses the current relative path anchors.
// Unpinned projects get them; a malformed pin is an error.
func DeclaringFileAnchors(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, RelativePathAnchorsBehavior)
}

// FilterTargetAnchor returns the directory relative targets of manifest are placed under, as
// `atmos vendor pull` resolves it, relative to the Atmos base path and with forward slashes, for
// filters that match target paths against `components/<type>`. It returns "" when that directory
// is outside the base path.
func FilterTargetAnchor(atmosConfig *schema.AtmosConfiguration, manifest string) (string, error) {
	defer perf.Track(atmosConfig, "vendor.FilterTargetAnchor")()

	anchors, err := DeclaringFileAnchors(atmosConfig)
	if err != nil {
		return "", err
	}
	base := ""
	if atmosConfig != nil {
		base = atmosConfig.BasePathAbsolute
		if base == "" {
			base = atmosConfig.BasePath
		}
	}
	dir := ResolveTargetBasePath(atmosConfig, base, manifest, anchors)
	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil //nolint:nilerr // A directory outside the base path has no anchor for the filter.
	}
	return filepath.ToSlash(rel), nil
}

// ResolveTargetBasePath returns the directory that relative `targets` paths in the vendor
// manifest are resolved against. The caller supplies the resolved Atmos base path.
//
// When the manifest location is declared in `atmos.yaml` via the `vendor.base_path` setting, the
// manifest is part of the Atmos configuration and can live anywhere (e.g. next to `atmos.yaml` in a
// dedicated config directory outside the repo root). In that case relative targets are resolved
// against the Atmos `base_path` — the same root that `components.terraform.base_path` and
// `stacks.base_path` are relative to — so vendored artifacts land where the rest of the
// configuration expects them, not next to the manifest.
//
// Otherwise the manifest was discovered next to the working directory, and relative targets stay
// relative to the manifest itself. Editions pinned before the vendor.relative_path_anchors change
// (declaringFileAnchors false) always resolve relative targets against the manifest's directory.
func ResolveTargetBasePath(atmosConfig *schema.AtmosConfiguration, basePath, vendorConfigFileName string, declaringFileAnchors bool) string {
	vendorConfigFilePath := filepath.Dir(vendorConfigFileName)

	if !declaringFileAnchors || atmosConfig == nil || atmosConfig.Vendor.BasePath == "" {
		return vendorConfigFilePath
	}

	if basePath == "" {
		return vendorConfigFilePath
	}

	if basePath != vendorConfigFilePath {
		log.Debug(
			"Resolving relative vendor targets against the Atmos base path",
			"vendor_config_file", vendorConfigFileName,
			"vendor_base_path", atmosConfig.Vendor.BasePath,
			"base_path", basePath,
		)
	}

	return basePath
}

// ResolveSourceBasePath returns the directory a relative local `source` is resolved against:
// the directory of the manifest that declared it, following the Atmos convention that a relative
// path in a configuration file is anchored to the file declaring it
// (see docs/prd/base-path-resolution-semantics.md).
//
// Sources pulled in through `spec.imports` are merged into one flat list, so without the per-source
// provenance recorded in BasePath they would all be anchored to the root manifest instead of the
// imported manifest that declares them. Falls back to the root manifest's directory for sources
// that carry no provenance: root sources (see RootManifestSources) and, in editions pinned before
// the vendor.relative_path_anchors change, every source (see AnchorSourcesToRootManifest).
func ResolveSourceBasePath(source *schema.AtmosVendorSource, vendorConfigFilePath string) string {
	if source != nil && source.BasePath != "" {
		return source.BasePath
	}
	return vendorConfigFilePath
}

// RootManifestSources returns a copy of the root manifest's sources without per-file provenance, so
// they resolve against the root anchor (filepath.Dir of the configured manifest path) as they always
// have. This matters when `vendor.base_path` names a directory: each manifest file in it is a root
// manifest, and its relative local sources keep resolving against the directory's parent, not the
// directory itself. Only sources merged in through `spec.imports` keep their declaring manifest's
// directory.
func RootManifestSources(sources []schema.AtmosVendorSource) []schema.AtmosVendorSource {
	roots := slices.Clone(sources)
	AnchorSourcesToRootManifest(roots)
	return roots
}

// AnchorSourcesToRootManifest drops per-file provenance from every source, restoring the anchor
// used before the vendor.relative_path_anchors change: all relative local sources, imported or not, resolve
// against the root manifest's directory.
func AnchorSourcesToRootManifest(sources []schema.AtmosVendorSource) {
	for i := range sources {
		sources[i].BasePath = ""
	}
}

// ResolveTargetPath resolves a single templated target path against the vendor target base
// path. Absolute targets are honored as-is — joining them to the base path would nest them under it.
func ResolveTargetPath(targetBasePath, target string) string {
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(targetBasePath, target)
}

// SourceType is how DetermineSourceType classifies a vendor source URI.
type SourceType struct {
	// UseOciScheme is set when the URI uses the oci:// scheme (the prefix is stripped).
	UseOciScheme bool
	// UseLocalFileSystem is set when the URI names a local path.
	UseLocalFileSystem bool
	// SourceIsLocalFile is set when that local path is a single file rather than a directory.
	SourceIsLocalFile bool
}

// DetermineSourceType classifies a vendor source URI as OCI, local, or remote. The sourceBasePath
// argument is the directory a relative local source is anchored to: the manifest that declared the
// source, see ResolveSourceBasePath.
func DetermineSourceType(uri *string, sourceBasePath string) (SourceType, error) {
	var st SourceType
	// Determine if the URI is an OCI scheme, a local file, or remote.
	if strings.HasPrefix(*uri, "oci://") {
		st.UseOciScheme = true
		*uri = strings.TrimPrefix(*uri, "oci://")
		return st, nil
	}

	absPath, err := u.JoinPathAndValidate(sourceBasePath, *uri)
	// If the URI contains path traversal, the path must resolve.
	if err != nil && strings.Contains(*uri, "..") && !strings.HasPrefix(*uri, "file://") {
		return st, fmt.Errorf("invalid source path '%s': %w", *uri, err)
	}
	if err == nil {
		// Write the anchored path back to the caller: the package is downloaded from this URI, so
		// leaving it relative would resolve it against the process working directory instead of the
		// manifest that declared it. Return here rather than falling through to url.Parse — the URI
		// is now a filesystem path, and parsing it as a URL would read a Windows drive letter
		// ("C:\...") as a scheme.
		*uri = absPath
		st.UseLocalFileSystem = true
		st.SourceIsLocalFile = u.FileExists(*uri)
		return st, nil
	}

	parsedURL, err := url.Parse(*uri)
	if err != nil {
		return st, err
	}
	if parsedURL.Scheme == "file" {
		*uri, _ = ResolveFileURIPath(*uri)
		if !filepath.IsAbs(*uri) {
			*uri = filepath.Join(sourceBasePath, *uri)
		}
		st.UseLocalFileSystem = true
		st.SourceIsLocalFile = u.FileExists(*uri)
	}

	return st, nil
}
