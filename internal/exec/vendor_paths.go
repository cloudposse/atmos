package exec

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/vendor"
)

// Path resolution for vendoring. Three questions get answered here, and they have different answers
// on purpose:
//
//   - Where is the vendor manifest?          resolveVendorConfigFilePath
//   - Where does a relative `source` point?  resolveVendorSourceBasePath (the declaring manifest)
//   - Where does a relative `target` land?   resolveVendorTargetBasePath (one root per project)
//
// Sources are anchored per manifest so an imported manifest stays self-contained; targets are
// anchored to a single root so splitting a manifest into imports never moves vendored artifacts.
//
// Both anchors changed for existing projects, so they are selected by edition: projects pinned
// before vendorPathAnchorsBehavior keep resolving relative targets and every relative local source
// against the root manifest's directory, as earlier releases did.

// vendorPathAnchorsBehavior is the edition behavior key for the anchors described above.
const vendorPathAnchorsBehavior = "vendor.relative_path_anchors"

// vendorDeclaringFileAnchors reports whether the active edition uses the current anchors: relative
// targets against the Atmos base path when `vendor.base_path` locates the manifest, and relative
// local sources in imported manifests against the manifest that declares them. Unpinned projects
// get the current anchors. A malformed pin or an unknown behavior key is returned as an error rather
// than silently selecting either path.
func vendorDeclaringFileAnchors(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, vendorPathAnchorsBehavior)
}

// getVendorDirToUse returns the appropriate vendor directory for file resolution. It prefers
// the precomputed VendorDirAbsolutePath (set by AtmosConfigAbsolutePaths, the same mechanism
// cloudposse/atmos#2864 uses for the top-level base_path), falling back to joining the raw
// BasePath/Vendor.BasePath for callers that construct an AtmosConfiguration by hand without
// running it through AtmosConfigAbsolutePaths first (e.g. tests). Mirrors getWorkflowsDirToUse
// and getBasePathToUse (validate_component.go).
func getVendorDirToUse(atmosConfig *schema.AtmosConfiguration) string {
	if atmosConfig.VendorDirAbsolutePath != "" {
		return atmosConfig.VendorDirAbsolutePath
	}
	// u.JoinPath (unlike filepath.Join) returns an already-absolute Vendor.BasePath as-is
	// instead of nesting it under BasePath. getBasePathToUse (not raw atmosConfig.BasePath)
	// keeps this consistent with getWorkflowsDirToUse's identical fallback.
	return u.JoinPath(getBasePathToUse(atmosConfig), atmosConfig.Vendor.BasePath)
}

// Helper function to resolve the vendor config file path.
func resolveVendorConfigFilePath(atmosConfig *schema.AtmosConfiguration, vendorConfigFile string, checkGlobalConfig bool) string {
	if checkGlobalConfig && atmosConfig.Vendor.BasePath != "" {
		if !filepath.IsAbs(atmosConfig.Vendor.BasePath) {
			return getVendorDirToUse(atmosConfig)
		}
		return atmosConfig.Vendor.BasePath
	}

	// Search for the vendor config file
	foundVendorConfigFile, fileExists := u.SearchConfigFile(vendorConfigFile)
	if !fileExists {
		pathToVendorConfig := filepath.Join(getBasePathToUse(atmosConfig), vendorConfigFile)
		foundVendorConfigFile, fileExists = u.SearchConfigFile(pathToVendorConfig)
		if !fileExists {
			return "" // File does not exist, but this is not an error
		}
	}
	return foundVendorConfigFile
}

// resolveVendorTargetBasePath returns the directory that relative `targets` paths in the vendor
// manifest are resolved against.
//
// When the manifest location is declared in `atmos.yaml` via the `vendor.base_path` setting, the
// manifest is part of the Atmos configuration and can live anywhere (e.g. next to `atmos.yaml` in a
// dedicated config directory outside the repo root). In that case relative targets are resolved
// against the Atmos `base_path` — the same root that `components.terraform.base_path` and
// `stacks.base_path` are relative to — so vendored artifacts land where the rest of the
// configuration expects them, not next to the manifest.
//
// Otherwise the manifest was discovered next to the working directory, and relative targets stay
// relative to the manifest itself. Editions pinned before vendorPathAnchorsBehavior
// (declaringFileAnchors false) always resolve relative targets against the manifest's directory.
func resolveVendorTargetBasePath(atmosConfig *schema.AtmosConfiguration, vendorConfigFileName string, declaringFileAnchors bool) string {
	vendorConfigFilePath := filepath.Dir(vendorConfigFileName)

	if !declaringFileAnchors || atmosConfig == nil || atmosConfig.Vendor.BasePath == "" {
		return vendorConfigFilePath
	}

	// Prefer the precomputed absolute base path: atmosConfig.BasePath keeps the value as written,
	// which may be relative to the config file rather than to the working directory.
	basePath := getBasePathToUse(atmosConfig)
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

// resolveVendorSourceBasePath returns the directory a relative local `source` is resolved against:
// the directory of the manifest that declared it, following the Atmos convention that a relative
// path in a configuration file is anchored to the file declaring it
// (see docs/prd/base-path-resolution-semantics.md).
//
// Sources pulled in through `spec.imports` are merged into one flat list, so without the per-source
// provenance recorded in BasePath they would all be anchored to the root manifest instead of the
// imported manifest that declares them. Falls back to the root manifest's directory for sources
// that carry no provenance: root sources (see rootManifestSources) and, in editions pinned before
// vendorPathAnchorsBehavior, every source (see anchorSourcesToRootManifest).
func resolveVendorSourceBasePath(source *schema.AtmosVendorSource, vendorConfigFilePath string) string {
	if source != nil && source.BasePath != "" {
		return source.BasePath
	}
	return vendorConfigFilePath
}

// rootManifestSources returns a copy of the root manifest's sources without per-file provenance, so
// they resolve against the root anchor (filepath.Dir of the configured manifest path) as they always
// have. This matters when `vendor.base_path` names a directory: each manifest file in it is a root
// manifest, and its relative local sources keep resolving against the directory's parent, not the
// directory itself. Only sources merged in through `spec.imports` keep their declaring manifest's
// directory.
func rootManifestSources(sources []schema.AtmosVendorSource) []schema.AtmosVendorSource {
	roots := slices.Clone(sources)
	for i := range roots {
		roots[i].BasePath = ""
	}
	return roots
}

// anchorSourcesToRootManifest drops per-file provenance from every source, restoring the anchor
// used before vendorPathAnchorsBehavior: all relative local sources, imported or not, resolve
// against the root manifest's directory.
func anchorSourcesToRootManifest(sources []schema.AtmosVendorSource) {
	for i := range sources {
		sources[i].BasePath = ""
	}
}

// resolveVendorTargetPath resolves a single templated target path against the vendor target base
// path. Absolute targets are honored as-is — joining them to the base path would nest them under it.
func resolveVendorTargetPath(targetBasePath, target string) string {
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(targetBasePath, target)
}

// vendorSourceType is how determineSourceType classifies a vendor source URI.
type vendorSourceType struct {
	// UseOciScheme is set when the URI uses the oci:// scheme (the prefix is stripped).
	UseOciScheme bool
	// UseLocalFileSystem is set when the URI names a local path.
	UseLocalFileSystem bool
	// SourceIsLocalFile is set when that local path is a single file rather than a directory.
	SourceIsLocalFile bool
}

// determineSourceType classifies a vendor source URI as OCI, local, or remote. The sourceBasePath
// argument is the directory a relative local source is anchored to: the manifest that declared the
// source, see resolveVendorSourceBasePath.
func determineSourceType(uri *string, sourceBasePath string) (vendorSourceType, error) {
	var st vendorSourceType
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
		*uri, _ = vendor.ResolveFileURIPath(*uri)
		if !filepath.IsAbs(*uri) {
			*uri = filepath.Join(sourceBasePath, *uri)
		}
		st.UseLocalFileSystem = true
		st.SourceIsLocalFile = u.FileExists(*uri)
	}

	return st, nil
}
