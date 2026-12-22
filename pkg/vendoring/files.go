package vendoring

import (
	"fmt"
	"os"
	"path/filepath"

	goyaml "go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/vendor"
	atmosyaml "github.com/cloudposse/atmos/pkg/yaml"
)

// CollectManifestFiles returns the ordered list of physical vendor manifest
// files reachable from vendorFile: the file itself followed by the files it
// imports (resolved relative to each importing file's directory, recursively and
// de-duplicated). Editing operates on these concrete files so changes land in
// the file that declares each source.
func CollectManifestFiles(vendorFile string) ([]string, error) {
	defer perf.Track(nil, "vendoring.CollectManifestFiles")()

	seen := map[string]bool{}
	var ordered []string
	if err := collectManifestFiles(vendorFile, seen, &ordered); err != nil {
		return nil, err
	}
	return ordered, nil
}

func collectManifestFiles(file string, seen map[string]bool, ordered *[]string) error {
	abs, err := filepath.Abs(file)
	if err != nil {
		abs = file
	}
	if seen[abs] {
		return nil
	}
	seen[abs] = true
	*ordered = append(*ordered, file)

	cfg, err := decodeVendorManifest(file)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	for _, imp := range cfg.Spec.Imports {
		if err := collectManifestFiles(resolveImportPath(dir, imp), seen, ordered); err != nil {
			return err
		}
	}
	return nil
}

// resolveImportPath resolves one `spec.imports` entry relative to the importing manifest's
// directory. An import written without a file extension resolves the same way `atmos vendor pull`
// resolves it: the first existing file with a .yaml, .yml, .yaml.tmpl, or .yml.tmpl extension,
// looked up from the working directory first (pull's anchor) and then from the manifest's directory.
// When none exists the joined path is returned unchanged, so reading it reports the missing file.
func resolveImportPath(dir, imp string) string {
	if filepath.IsAbs(imp) {
		return findImportExtension(imp)
	}
	if filepath.Ext(imp) == "" {
		if found, ok := u.SearchConfigFile(imp); ok {
			return found
		}
	}
	return findImportExtension(filepath.Join(dir, imp))
}

// findImportExtension appends the first existing config-file extension to an extensionless path.
// Paths that already have an extension, or match no file, are returned unchanged.
func findImportExtension(importPath string) string {
	if filepath.Ext(importPath) != "" {
		return importPath
	}
	if found, ok := u.SearchConfigFile(importPath); ok {
		return found
	}
	return importPath
}

// FindSource scans the given manifest files for a source declaring component and
// returns it along with the file that declares it.
func FindSource(files []string, component string) (*schema.AtmosVendorSource, string, error) {
	defer perf.Track(nil, "vendoring.FindSource")()

	for _, file := range files {
		sources, err := readVendorSources(file)
		if err != nil {
			return nil, "", err
		}
		for i := range sources {
			if sources[i].Component == component {
				return &sources[i], file, nil
			}
		}
	}
	return nil, "", fmt.Errorf("%w: component %q", errUtils.ErrVendorSourceNotFound, component)
}

// minimalVendorConfig captures only the fields update/diff need from a vendor
// manifest.
type minimalVendorConfig struct {
	Spec struct {
		Imports  []string                    `yaml:"imports"`
		Sources  []minimalVendorSource       `yaml:"sources"`
		Settings *schema.AtmosVendorSettings `yaml:"settings"`
	} `yaml:"spec"`
}

type minimalVendorSource struct {
	Component   string                    `yaml:"component"`
	Source      string                    `yaml:"source"`
	Version     string                    `yaml:"version"`
	Targets     schema.AtmosVendorTargets `yaml:"targets"`
	Tags        []string                  `yaml:"tags"`
	Constraints *schema.VendorConstraints `yaml:"constraints"`
}

// decodeVendorManifest plain-decodes a vendor manifest into the minimal shape
// used by update/diff.
func decodeVendorManifest(file string) (*minimalVendorConfig, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrReadVendorFile, err)
	}
	var cfg minimalVendorConfig
	if err := goyaml.Unmarshal(content, &cfg); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errUtils.ErrParseVendorFile, file, err)
	}
	return &cfg, nil
}

// ComponentVersionPath resolves the dot-notation path addressing a component's
// pinned version (e.g. "spec.sources[2].version"), searching vendorFile and
// every manifest it imports (recursively). The source is matched by component
// name, so manifest ordering does not matter; the returned path reflects the
// component's array index within the file that declares it, which is also
// returned as declaringFile -- it may differ from vendorFile when the
// component is declared only in an imported manifest. Returns an error
// wrapping atmosyaml.ErrYAMLPathNotFound if the component is not declared
// anywhere in the chain.
func ComponentVersionPath(vendorFile, component string) (path, declaringFile string, err error) {
	defer perf.Track(nil, "vendoring.ComponentVersionPath")()

	// Surface a read failure the same way atmosyaml.GetFile/QueryFile do
	// (wrapping atmosyaml.ErrReadFile) so callers see a consistent sentinel
	// regardless of which underlying primitive resolved the file.
	if _, err := os.ReadFile(vendorFile); err != nil {
		return "", "", fmt.Errorf("%w: %w", atmosyaml.ErrReadFile, err)
	}

	files, err := CollectManifestFiles(vendorFile)
	if err != nil {
		return "", "", err
	}
	for _, file := range files {
		sources, err := readVendorSources(file)
		if err != nil {
			return "", "", err
		}
		for i := range sources {
			if sources[i].Component == component {
				return fmt.Sprintf("spec.sources[%d].version", i), file, nil
			}
		}
	}
	return "", "", fmt.Errorf("%w: component %q not found in %s", atmosyaml.ErrYAMLPathNotFound, component, vendorFile)
}

// SetComponentVersion sets the version for a component in a vendor manifest
// file (or one of the files it imports), preserving comments/anchors/
// formatting. The edit targets the matching source by component name (not by
// index), so reordering the manifest is safe. Returns an error wrapping
// atmosyaml.ErrYAMLPathNotFound if the component is not declared anywhere in
// vendorFile's import chain.
func SetComponentVersion(vendorFile, component, version string) error {
	defer perf.Track(nil, "vendoring.SetComponentVersion")()

	_, declaringFile, err := ComponentVersionPath(vendorFile, component)
	if err != nil {
		return err
	}
	return withVersionFileLock(declaringFile, func() error {
		// Re-resolve the component's index in the locked physical file. Following
		// imports again could edit a different file without holding its lock.
		sources, err := readVendorSources(declaringFile)
		if err != nil {
			return err
		}
		for i := range sources {
			if sources[i].Component == component {
				path := fmt.Sprintf("spec.sources[%d].version", i)
				_, err = atmosyaml.SetFileWithType(declaringFile, path, version, atmosyaml.TypeString)
				return err
			}
		}
		return fmt.Errorf("%w: component %q no longer declared in %s", atmosyaml.ErrYAMLPathNotFound, component, declaringFile)
	})
}

func setComponentVersionUnlocked(vendorFile, component, version string) error {
	defer perf.Track(nil, "vendoring.SetComponentVersion")()

	path, declaringFile, err := ComponentVersionPath(vendorFile, component)
	if err != nil {
		return err
	}
	_, err = atmosyaml.SetFileWithType(declaringFile, path, version, atmosyaml.TypeString)
	return err
}

// readVendorSources returns the sources declared directly in a manifest file
// (not merged across imports), as schema.AtmosVendorSource values.
func readVendorSources(file string) ([]schema.AtmosVendorSource, error) {
	cfg, err := decodeVendorManifest(file)
	if err != nil {
		return nil, err
	}
	sources := make([]schema.AtmosVendorSource, 0, len(cfg.Spec.Sources))
	for _, s := range cfg.Spec.Sources {
		sources = append(sources, schema.AtmosVendorSource{
			Component:   s.Component,
			Source:      s.Source,
			Version:     s.Version,
			Targets:     s.Targets,
			Tags:        s.Tags,
			Constraints: s.Constraints,
		})
	}
	vendor.SetSourceTargetBasePath(sources, vendor.ManifestTargetBasePath(&schema.AtmosVendorSpec{Settings: cfg.Spec.Settings}), file)
	return sources, nil
}
