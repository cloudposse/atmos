package exec

import (
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Path resolution for vendoring. Three questions get answered here, and they have different answers
// on purpose:
//
//   - Where is the vendor manifest?          resolveVendorConfigFilePath
//   - Where does a relative `source` point?  vendor.ResolveSourceBasePath (the declaring manifest)
//   - Where does a relative `target` land?   vendor.ResolveTargetBasePath (one root per project)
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
