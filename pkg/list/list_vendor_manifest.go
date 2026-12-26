package list

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/list/extract"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendor"
)

// vendorTargetTemplateData is the data a vendor target path is rendered with, matching the data
// `atmos vendor pull` renders the same target with.
type vendorTargetTemplateData struct {
	Component string
	Version   string
}

// vendorManifestInfos lists every target of every source in the project's vendor manifest. The
// manifest is located, merged, and expanded exactly as `atmos vendor pull` does it:
//   - `vendor.base_path` from atmos.yaml when set (a file, or a directory of manifests), otherwise
//     `vendor.yaml` in the working directory or the Atmos base path;
//   - every manifest reachable through `spec.imports`, recursively;
//   - target paths rendered as Go templates with the same template functions (including Sprig).
//
// A project without a vendor manifest returns no rows and no error.
func vendorManifestInfos(atmosConfig *schema.AtmosConfiguration) ([]extract.VendorInfo, error) {
	vendorConfig, found, manifestFile, err := exec.ReadAndProcessVendorConfigFile(atmosConfig, cfg.AtmosVendorConfigFileName, true)
	if err != nil {
		if errors.Is(err, exec.ErrVendoringNotConfigured) {
			log.Debug("Vendor manifest location does not exist", "vendor_base_path", atmosConfig.Vendor.BasePath)
			return nil, nil
		}
		return nil, err
	}
	if !found {
		log.Debug("No vendor manifest found")
		return nil, nil
	}

	sources, _, err := exec.ProcessVendorImports(
		atmosConfig,
		manifestFile,
		vendorConfig.Spec.Imports,
		vendorConfig.Spec.Sources,
		[]string{manifestFile},
	)
	if err != nil {
		return nil, err
	}
	if err := vendor.ApplyTargetBasePathEdition(atmosConfig, sources); err != nil {
		return nil, err
	}

	var vendorInfos []extract.VendorInfo
	for i := range sources {
		vendorInfos = append(vendorInfos, sourceVendorInfos(atmosConfig, i, &sources[i], manifestFile)...)
	}
	return vendorInfos, nil
}

// sourceVendorInfos returns one row per target of a vendor manifest source.
func sourceVendorInfos(atmosConfig *schema.AtmosConfiguration, index int, source *schema.AtmosVendorSource, rootManifest string) []extract.VendorInfo {
	manifestFile := source.File
	if manifestFile == "" {
		manifestFile = rootManifest
	}
	manifest := vendorManifestDisplayPath(atmosConfig, manifestFile)

	infos := make([]extract.VendorInfo, 0, len(source.Targets))
	for j := range source.Targets {
		target := &source.Targets[j]
		// Use the target's version if set, otherwise fall back to the source-level version.
		version := source.Version
		if target.Version != "" {
			version = target.Version
		}
		// A relative target is shown under the manifest's `spec.settings.base_path`, where `vendor pull` places it.
		folder := renderVendorTarget(atmosConfig, fmt.Sprintf("target-%d-%d", index, j), target.Path, source.Component, version)
		infos = append(infos, extract.VendorInfo{
			Component: source.Component,
			Type:      extract.VendorTypeVendor,
			Manifest:  manifest,
			Folder:    vendor.TargetDisplayPath(source.TargetBasePath, folder),
			Tags:      source.Tags,
		})
	}
	return infos
}

// renderVendorTarget renders a target path template with the component and version, using the
// same template engine and functions as `atmos vendor pull`. A template that fails to render is
// listed as written, so one malformed target does not hide the rest of the manifest.
func renderVendorTarget(atmosConfig *schema.AtmosConfiguration, name, target, component, version string) string {
	if !strings.Contains(target, "{{") {
		return target
	}
	rendered, err := exec.ProcessTmpl(atmosConfig, name, target, vendorTargetTemplateData{Component: component, Version: version}, false)
	if err != nil {
		log.Debug("Failed to render vendor target template", "target", target, "component", component, "error", err)
		return target
	}
	return rendered
}

// vendorManifestDisplayPath shows a manifest path relative to the Atmos base path when the
// manifest lives under it, and as given otherwise.
func vendorManifestDisplayPath(atmosConfig *schema.AtmosConfiguration, manifestFile string) string {
	absFile, err := filepath.Abs(manifestFile)
	if err != nil {
		return manifestFile
	}
	basePath := atmosConfig.BasePathAbsolute
	if basePath == "" {
		basePath = atmosConfig.BasePath
	}
	absBase, err := filepath.Abs(basePath)
	if err != nil {
		return manifestFile
	}
	rel, err := filepath.Rel(absBase, absFile)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return manifestFile
	}
	return rel
}
