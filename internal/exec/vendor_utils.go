package exec

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/pkg/errors"
	"github.com/samber/lo"
	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
	"github.com/cloudposse/atmos/pkg/vendoring/version"
)

// Dedicated logger for stderr to keep stdout clean of detailed messaging, e.g. for files vendoring.
var StderrLogger = func() *log.AtmosLogger {
	// Inherit the global color policy while retaining a dedicated stderr destination.
	l := log.Default().With()
	l.SetOutput(os.Stderr)
	return l
}()

var (
	ErrVendorComponents              = errors.New("failed to vendor components")
	ErrSourceMissing                 = errors.New("'source' must be specified in 'sources' in the vendor config file")
	ErrTargetsMissing                = errors.New("'targets' must be specified for the source in the vendor config file")
	ErrVendorConfigSelfImport        = errors.New("vendor config file imports itself in 'spec.imports'")
	ErrMissingVendorConfigDefinition = errors.New("either 'spec.sources' or 'spec.imports' (or both) must be defined in the vendor config file")
	ErrVendoringNotConfigured        = errors.New("Vendoring is not configured. To set up vendoring, please see https://atmos.tools/core-concepts/vendor/")
	ErrPermissionDenied              = errors.New("Permission denied when accessing")
	ErrEmptySources                  = errors.New("'spec.sources' is empty in the vendor config file and the imports")
	ErrNoComponentsWithTags          = errors.New("there are no components in the vendor config file")
	ErrNoYAMLConfigFiles             = errors.New("no YAML configuration files found in directory")
	ErrDuplicateComponents           = errors.New("duplicate component names")
	ErrDuplicateImport               = errors.New("Duplicate import")
	ErrDuplicateComponentsFound      = errors.New("duplicate component")
	ErrComponentNotDefined           = errors.New("the flag '--component' is passed, but the component is not defined in any of the 'sources' in the vendor config file and the imports")
)

type processTargetsParams struct {
	ctx          context.Context
	AtmosConfig  *schema.AtmosConfiguration
	IndexSource  int
	Source       *schema.AtmosVendorSource
	TemplateData struct{ Component, Version string }
	// SourceBasePath is the directory that a relative local `source` is resolved against: the
	// directory of the manifest that declared it. See vendor.ResolveSourceBasePath.
	SourceBasePath string
	// TargetBasePath is the directory that relative `targets` paths are resolved against.
	// See vendor.ResolveTargetBasePath.
	TargetBasePath    string
	URI               string
	SourceTemplate    string // Raw un-templated source URL for per-target version re-resolution.
	PkgType           install.PkgType
	SourceIsLocalFile bool
	// RawVersion is the source-level declared version, populated only when it was a semver range
	// (TemplateData.Version already carries its resolved concrete value) -- see
	// install.VendorPackage.RawVersion.
	RawVersion string
	// RefreshLock forces fresh semver-range resolution for any per-target version override --
	// see resolveEffectiveVersion.
	RefreshLock bool
	// Lister overrides the remote Git tag lister for any per-target version override -- see
	// vendorSourceParams.lister's doc comment.
	Lister version.RemoteLister
}
type executeVendorOptions struct {
	ctx                  context.Context
	collect              *[]install.VendorPackage
	atmosConfig          *schema.AtmosConfiguration
	vendorConfigFileName string
	atmosVendorSpec      schema.AtmosVendorSpec
	component            string
	tags                 []string
	dryRun               bool
	refreshLock          bool
	// lockEnforcement is one of install.LockEnforcementSilent/Warn/Strict; see VendorFlags.LockEnforcement.
	lockEnforcement string
}

// basePath returns the resolved Atmos base path when a configuration is available.
func (p *executeVendorOptions) basePath() string {
	if p.atmosConfig == nil {
		return ""
	}
	return getBasePathToUse(p.atmosConfig)
}

type vendorSourceParams struct {
	ctx                  context.Context
	atmosConfig          *schema.AtmosConfiguration
	sources              []schema.AtmosVendorSource
	component            string
	tags                 []string
	vendorConfigFileName string
	vendorConfigFilePath string
	// targetBasePath is the directory that relative `targets` paths are resolved against -- see
	// vendor.ResolveTargetBasePath.
	targetBasePath string
	// refreshLock forces fresh semver-range version resolution (bypassing any matching
	// vendor.lock.yaml receipt) for range-declared `version:` sources -- see resolveEffectiveVersion.
	refreshLock bool
	// lister overrides the remote Git tag lister used to resolve a semver-range `version:`. Nil in
	// every production call path (install.ResolveDeclaredVersion defaults to version.DefaultLister);
	// only ever set by tests, so a range's resolution can be verified without real network access.
	lister version.RemoteLister
}

// ReadAndProcessVendorConfigFile reads and processes the Atmos vendoring config file `vendor.yaml`.
func ReadAndProcessVendorConfigFile(
	atmosConfig *schema.AtmosConfiguration,
	vendorConfigFile string,
	checkGlobalConfig bool,
) (schema.AtmosVendorConfig, bool, string, error) {
	defer perf.Track(atmosConfig, "exec.ReadAndProcessVendorConfigFile")()

	var vendorConfig schema.AtmosVendorConfig
	vendorConfig.Spec.Sources = []schema.AtmosVendorSource{} // Initialize empty sources slice

	// Determine the vendor config file path
	foundVendorConfigFile := resolveVendorConfigFilePath(atmosConfig, vendorConfigFile, checkGlobalConfig)
	if foundVendorConfigFile == "" {
		log.Debug("Vendor config file not found", "file", vendorConfigFile)
		return vendorConfig, false, "", nil
	}

	// Validate and process the vendor config file or directory
	configFiles, err := getConfigFiles(foundVendorConfigFile)
	if err != nil {
		return vendorConfig, false, "", err
	}

	// Merge all config files into a single vendor configuration
	vendorConfig, err = mergeVendorConfigFiles(configFiles)
	if err != nil {
		return vendorConfig, false, "", err
	}

	return vendorConfig, true, foundVendorConfigFile, nil
}

// Helper function to get config files from a path (file or directory).
func getConfigFiles(path string) ([]string, error) {
	fileInfo, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrVendoringNotConfigured
		}
		if os.IsPermission(err) {
			return nil, fmt.Errorf("%w '%s'. Please check the file permissions", ErrPermissionDenied, displayPath(path))
		}
		return nil, fmt.Errorf("An error occurred while accessing the vendoring configuration: %w", err)
	}

	if fileInfo.IsDir() {
		matches, err := doublestar.Glob(os.DirFS(path), "*.{yaml,yml}")
		if err != nil {
			return nil, err
		}

		if len(matches) == 0 {
			return nil, fmt.Errorf("%w '%s'", ErrNoYAMLConfigFiles, displayPath(path))
		}
		for i, match := range matches {
			matches[i] = filepath.Join(path, match)
		}
		sort.Strings(matches)
		return matches, nil
	}
	return []string{path}, nil
}

// Helper function to merge multiple config files into a single vendor configuration.
func mergeVendorConfigFiles(configFiles []string) (schema.AtmosVendorConfig, error) {
	var vendorConfig schema.AtmosVendorConfig
	sourceMap := make(map[string]bool) // Track unique sources by component name
	importMap := make(map[string]bool) // Track unique imports

	for _, configFile := range configFiles {
		var currentConfig schema.AtmosVendorConfig
		yamlFile, err := os.ReadFile(configFile)
		if err != nil {
			return vendorConfig, err
		}
		if err := yaml.Unmarshal(yamlFile, &currentConfig); err != nil {
			return vendorConfig, err
		}

		// Each manifest's `spec.settings.base_path` applies only to the sources it declares.
		vendor.SetSourceTargetBasePath(currentConfig.Spec.Sources, vendor.ManifestTargetBasePath(&currentConfig.Spec), configFile)

		// Merge sources, checking for duplicates
		for i := range currentConfig.Spec.Sources {
			source := currentConfig.Spec.Sources[i]
			if source.Component != "" {
				if sourceMap[source.Component] {
					return vendorConfig, fmt.Errorf("%w '%s' found in config file '%s'", ErrDuplicateComponentsFound, source.Component, displayPath(configFile))
				}
				sourceMap[source.Component] = true
			}
			// Record which manifest declared this source before it's merged into the flat list, so a
			// relative local `source` can be anchored to that manifest's directory. Set here rather
			// than in ProcessVendorImports because a single import can name a directory of
			// manifests, and each file in it anchors its own sources.
			source.BasePath = filepath.Dir(configFile)
			if source.File == "" {
				source.File = configFile
			}
			vendorConfig.Spec.Sources = append(vendorConfig.Spec.Sources, source)
		}

		// Merge imports, checking for duplicates
		for _, imp := range currentConfig.Spec.Imports {
			if !importMap[imp] {
				importMap[imp] = true
				vendorConfig.Spec.Imports = append(vendorConfig.Spec.Imports, imp)
			}
		}
	}
	return vendorConfig, nil
}

// ExecuteAtmosVendorInternal downloads the artifacts from the sources and writes them to the targets.
func ExecuteAtmosVendorInternal(params *executeVendorOptions) error {
	defer perf.Track(nil, "exec.ExecuteAtmosVendorInternal")()

	vendorConfigFilePath := filepath.Dir(params.vendorConfigFileName)
	declaringFileAnchors, err := vendorDeclaringFileAnchors(params.atmosConfig)
	if err != nil {
		return err
	}
	targetBasePath := vendor.ResolveTargetBasePath(params.atmosConfig, params.basePath(), params.vendorConfigFileName, declaringFileAnchors)

	// logInitialMessage applies displayPath to what it prints; params.vendorConfigFileName itself
	// stays untouched (and possibly absolute) for the actual file/source resolution below.
	logInitialMessage(params.vendorConfigFileName, params.tags, targetBasePath)
	if len(params.atmosVendorSpec.Sources) == 0 && len(params.atmosVendorSpec.Imports) == 0 {
		return fmt.Errorf("%w '%s'", ErrMissingVendorConfigDefinition, displayPath(params.vendorConfigFileName))
	}
	// Process imports and return all sources from all the imports and from `vendor.yaml`. Root
	// sources keep the root anchor; only imported sources carry their declaring manifest's directory.
	sources, _, err := ProcessVendorImports(
		params.atmosConfig,
		params.vendorConfigFileName,
		params.atmosVendorSpec.Imports,
		vendor.RootManifestSources(params.atmosVendorSpec.Sources),
		[]string{params.vendorConfigFileName},
	)
	if err != nil {
		return err
	}
	if !declaringFileAnchors {
		vendor.AnchorSourcesToRootManifest(sources)
	}
	if err := vendor.ApplyTargetBasePathEdition(params.atmosConfig, sources); err != nil {
		return err
	}

	if len(sources) == 0 {
		return fmt.Errorf("%w %s", ErrEmptySources, displayPath(params.vendorConfigFileName))
	}

	if err := validateTagsAndComponents(sources, params.vendorConfigFileName, params.component, params.tags); err != nil {
		return err
	}

	sourceParams := &vendorSourceParams{
		ctx:                  params.ctx,
		atmosConfig:          params.atmosConfig,
		sources:              sources,
		component:            params.component,
		tags:                 params.tags,
		vendorConfigFileName: params.vendorConfigFileName,
		vendorConfigFilePath: vendorConfigFilePath,
		targetBasePath:       targetBasePath,
		refreshLock:          params.refreshLock,
	}
	packages, err := processAtmosVendorSource(sourceParams)
	if err != nil {
		return err
	}
	opts := install.InstallOptions{DryRun: params.dryRun, RefreshLock: params.refreshLock, LockEnforcement: params.lockEnforcement, Collect: params.collect, Context: params.ctx}
	if len(packages) > 0 {
		return executeVendorModel(packages, opts, params.atmosConfig)
	}
	return nil
}

func validateTagsAndComponents(
	sources []schema.AtmosVendorSource,
	vendorConfigFileName string,
	component string,
	tags []string,
) error {
	components := lo.FilterMap(sources, func(s schema.AtmosVendorSource, _ int) (string, bool) {
		return s.Component, s.Component != ""
	})

	if duplicates := lo.FindDuplicates(components); len(duplicates) > 0 {
		return fmt.Errorf("%w %v in the vendor config file '%s' and the imports",
			ErrDuplicateComponents, duplicates, displayPath(vendorConfigFileName))
	}

	// Component existence is checked before any tags reasoning below, so an undeclared --component
	// is always reported as such -- never masked behind a tags-mismatch message just because --tags
	// also happens to match nothing.
	if component != "" && !slices.Contains(components, component) {
		return fmt.Errorf("%w component '%s', file '%s'",
			ErrComponentNotDefined, component, displayPath(vendorConfigFileName))
	}

	if len(tags) == 0 {
		return nil
	}

	// Tag matching is scoped to the components actually in play: just the named --component if one
	// was given, never a different, out-of-scope component. Checking tags globally across every
	// declared source let a mismatched --component/--tags pair (e.g. "-c vpc --tags compute" where
	// only "eks" has the "compute" tag) pass this check on the strength of a component the user
	// never asked for, then silently filter down to zero packages later with no error.
	if component != "" {
		var declaredTags []string
		for i := range sources {
			if sources[i].Component == component {
				declaredTags = sources[i].Tags
				break
			}
		}
		if len(lo.Intersect(tags, declaredTags)) == 0 {
			return errUtils.Build(errUtils.ErrInvalidArgumentError).
				WithExplanation("No components matched the given selector.").
				WithHint(fmt.Sprintf("component '%s' does not declare any of the requested tags %v.", component, tags)).
				Err()
		}
		return nil
	}

	componentTags := lo.FlatMap(sources, func(s schema.AtmosVendorSource, _ int) []string {
		return s.Tags
	})
	if len(lo.Intersect(tags, componentTags)) == 0 {
		return fmt.Errorf("%w '%s' tagged with the tags %v",
			ErrNoComponentsWithTags, displayPath(vendorConfigFileName), tags)
	}

	return nil
}

func processAtmosVendorSource(params *vendorSourceParams) ([]install.VendorPackage, error) {
	var packages []install.VendorPackage
	for indexSource := range params.sources {
		pkgs, skip, err := processAtmosVendorSourceEntry(params, indexSource)
		if err != nil {
			return nil, err
		}
		if skip {
			continue
		}
		packages = append(packages, pkgs...)
	}

	return packages, nil
}

// processAtmosVendorSourceEntry resolves and installs the packages for the single vendor.yaml
// source at params.sources[indexSource]. Skip is true when shouldSkipSource excludes this source
// based on the requested component/tags filter, in which case pkgs and err are both zero-valued.
func processAtmosVendorSourceEntry(params *vendorSourceParams, indexSource int) (pkgs []install.VendorPackage, skip bool, err error) {
	if shouldSkipSource(&params.sources[indexSource], params.component, params.tags) {
		return nil, true, nil
	}

	if err := validateSourceFields(&params.sources[indexSource], params.vendorConfigFileName); err != nil {
		return nil, false, err
	}

	resolution, err := resolveAtmosVendorSource(params, indexSource)
	if err != nil {
		return nil, false, err
	}

	// Anchor a relative local `source` to the manifest that declared it, which is not necessarily
	// the root manifest: sources merged in from `spec.imports` carry their own provenance.
	sourceBasePath := vendor.ResolveSourceBasePath(&params.sources[indexSource], params.vendorConfigFilePath)

	// Process each target within the source.
	pkgs, err = processTargets(&processTargetsParams{
		ctx:               params.ctx,
		AtmosConfig:       params.atmosConfig,
		IndexSource:       indexSource,
		Source:            &params.sources[indexSource],
		TemplateData:      resolution.TemplateData,
		SourceBasePath:    sourceBasePath,
		TargetBasePath:    params.targetBasePath,
		URI:               resolution.URI,
		SourceTemplate:    params.sources[indexSource].Source,
		PkgType:           resolution.PkgType,
		SourceIsLocalFile: resolution.SourceIsLocalFile,
		RawVersion:        resolution.RawVersion,
		RefreshLock:       params.refreshLock,
		Lister:            params.lister,
	})
	if err != nil {
		return nil, false, err
	}
	return pkgs, false, nil
}

// atmosVendorSourceResolution is resolveAtmosVendorSource's result: the templated source URI (with
// a range-declared `version:` already resolved to a concrete version -- see resolveEffectiveVersion),
// its classification, and the template data used to produce it (reused unchanged for every target
// that doesn't declare its own version override).
type atmosVendorSourceResolution struct {
	URI               string
	TemplateData      struct{ Component, Version string }
	PkgType           install.PkgType
	SourceIsLocalFile bool
	// RawVersion is the source-level declared version, populated only when it was a semver range --
	// see install.VendorPackage.RawVersion.
	RawVersion string
}

// resolveAtmosVendorSource resolves params.sources[indexSource]'s declared version, templates it
// into the source URI, and classifies the result (OCI/local/remote) -- the shared preamble
// processAtmosVendorSourceEntry needs before it can process each of the source's targets.
func resolveAtmosVendorSource(params *vendorSourceParams, indexSource int) (*atmosVendorSourceResolution, error) {
	src := &params.sources[indexSource]
	resolvedVersion, rawVersion, err := install.ResolveEffectiveVersionContext(params.ctx, &install.ResolveEffectiveVersionInputs{
		AtmosConfig: params.atmosConfig,
		Name:        src.Component,
		Source:      src.Source,
		RawVersion:  src.Version,
		Constraints: src.Constraints,
		RefreshLock: params.refreshLock,
		Lister:      params.lister,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve version for component %q: %w", src.Component, err)
	}

	tmplData := struct {
		Component string
		Version   string
	}{src.Component, resolvedVersion}

	// Parse 'source' template
	uri, err := ProcessTmpl(params.atmosConfig, fmt.Sprintf("source-%d", indexSource), src.Source, tmplData, false)
	if err != nil {
		return nil, err
	}

	// Normalize the URI to handle triple-slash pattern (///), which indicates cloning from
	// the root of the repository. This pattern broke in go-getter v1.7.9 due to CVE-2025-8959
	// security fixes.
	uri = normalizeVendorURI(uri)

	// Anchor a relative local `source` to the manifest that declared it (imported manifests carry
	// their own provenance), not the root manifest -- see vendor.ResolveSourceBasePath.
	sourceBasePath := vendor.ResolveSourceBasePath(src, params.vendorConfigFilePath)

	st, err := vendor.DetermineSourceType(&uri, sourceBasePath)
	if err != nil {
		return nil, err
	}
	if !st.UseLocalFileSystem {
		if err := u.ValidateURI(uri); err != nil {
			if strings.Contains(uri, "..") {
				return nil, fmt.Errorf("invalid URI for component %s: %w: Please ensure the source is a valid local path", src.Component, err)
			}
			return nil, fmt.Errorf("invalid URI for component %s: %w", src.Component, err)
		}
	}

	return &atmosVendorSourceResolution{
		URI:               uri,
		TemplateData:      tmplData,
		PkgType:           install.DeterminePackageType(st.UseOciScheme, st.UseLocalFileSystem),
		SourceIsLocalFile: st.SourceIsLocalFile,
		RawVersion:        rawVersion,
	}, nil
}

// resolvedTarget holds the resolved URI, version, template data, and source classification for a single target.
type resolvedTarget struct {
	uri               string
	version           string
	rawVersion        string
	tmplData          struct{ Component, Version string }
	pkgType           install.PkgType
	sourceIsLocalFile bool
}

// resolveTargetOverride re-resolves the source URI and classification when a target has a version override.
func resolveTargetOverride(params *processTargetsParams, indexTarget int, tgt schema.AtmosVendorTarget) (*resolvedTarget, error) {
	resolvedVersion, rawVersion, err := install.ResolveEffectiveVersionContext(params.ctx, &install.ResolveEffectiveVersionInputs{
		AtmosConfig:   params.AtmosConfig,
		Name:          params.Source.Component,
		Source:        params.SourceTemplate,
		RawVersion:    tgt.Version,
		Constraints:   params.Source.Constraints,
		Discriminator: fmt.Sprintf("target-%d", indexTarget),
		RefreshLock:   params.RefreshLock,
		Lister:        params.Lister,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve version for component %q target %d: %w", params.Source.Component, indexTarget, err)
	}

	tmplData := struct{ Component, Version string }{
		Component: params.TemplateData.Component,
		Version:   resolvedVersion,
	}

	// Re-template the source URL with the target-specific version.
	effectiveURI, err := ProcessTmpl(
		params.AtmosConfig,
		fmt.Sprintf("source-%d-target-%d", params.IndexSource, indexTarget),
		params.SourceTemplate,
		tmplData,
		false,
	)
	if err != nil {
		return nil, err
	}
	effectiveURI = normalizeVendorURI(effectiveURI)

	// Recompute source classification from the re-resolved URI, since per-target version
	// overrides may produce a URI with a different scheme or locality than the source-level URI.
	st, err := vendor.DetermineSourceType(&effectiveURI, params.SourceBasePath)
	if err != nil {
		return nil, err
	}
	if !st.UseLocalFileSystem {
		if err := u.ValidateURI(effectiveURI); err != nil {
			return nil, fmt.Errorf("invalid URI for component %s: %w", params.Source.Component, err)
		}
	}

	return &resolvedTarget{
		uri:               effectiveURI,
		version:           resolvedVersion,
		rawVersion:        rawVersion,
		tmplData:          tmplData,
		pkgType:           install.DeterminePackageType(st.UseOciScheme, st.UseLocalFileSystem),
		sourceIsLocalFile: st.SourceIsLocalFile,
	}, nil
}

func processTargets(params *processTargetsParams) ([]install.VendorPackage, error) {
	var packages []install.VendorPackage
	for indexTarget, tgt := range params.Source.Targets {
		// Determine the effective template data and URI for this target.
		tmplData := params.TemplateData
		effectiveURI := params.URI
		// Default to the source-level resolved version/raw-range (TemplateData.Version is already
		// the resolved concrete version; RawVersion is empty unless it was a range).
		effectiveVersion := params.TemplateData.Version
		effectiveRawVersion := params.RawVersion
		// Default to source-level classification.
		pType := params.PkgType
		sourceIsLocalFile := params.SourceIsLocalFile

		// If the target has its own version, override template data and re-resolve the source URI.
		if tgt.Version != "" {
			resolved, err := resolveTargetOverride(params, indexTarget, tgt)
			if err != nil {
				return nil, err
			}
			effectiveURI = resolved.uri
			effectiveVersion = resolved.version
			effectiveRawVersion = resolved.rawVersion
			tmplData = resolved.tmplData
			pType = resolved.pkgType
			sourceIsLocalFile = resolved.sourceIsLocalFile
		}

		// Template-expand the target path.
		target, err := ProcessTmpl(params.AtmosConfig, fmt.Sprintf("target-%d-%d", params.IndexSource, indexTarget), tgt.Path, tmplData, false)
		if err != nil {
			return nil, err
		}
		// Resolve the target against its base path, under the manifest's `spec.settings.base_path`
		// when set; absolute targets are honored as-is.
		targetPath := vendor.ResolveSourceTargetPath(params.TargetBasePath, params.Source.TargetBasePath, target)
		// Resolve to absolute so the vendor lock's target-containment check (pkg/vendoring/lockfile)
		// compares two absolute paths; a relative TargetBasePath otherwise makes targetPath relative
		// to CWD, which the lock validation cannot reliably relate back to BasePath.
		targetPath, err = filepath.Abs(targetPath)
		if err != nil {
			return nil, fmt.Errorf("resolve target path: %w", err)
		}
		pkgName := params.Source.Component
		if pkgName == "" {
			pkgName = effectiveURI
		}
		// Create package.
		p := install.NewAtmosVendorPackage(&install.AtmosPackageParams{
			Name:              pkgName,
			URI:               effectiveURI,
			TargetPath:        targetPath,
			Version:           effectiveVersion,
			RawVersion:        effectiveRawVersion,
			PkgType:           pType,
			SourceIsLocalFile: sourceIsLocalFile,
			Source:            *params.Source,
		})
		packages = append(packages, p)
	}
	return packages, nil
}

// ProcessVendorImports processes all imports recursively and returns a list of sources: every
// source declared in the imported manifests (in import order), followed by sources. The allImports argument is
// the import chain seen so far (start it with the root manifest path), used to reject cycles.
// Both `atmos vendor pull` and `atmos list vendor` resolve manifest imports through it.
func ProcessVendorImports(
	atmosConfig *schema.AtmosConfiguration,
	vendorConfigFile string,
	imports []string,
	sources []schema.AtmosVendorSource,
	allImports []string,
) ([]schema.AtmosVendorSource, []string, error) {
	defer perf.Track(atmosConfig, "exec.ProcessVendorImports")()

	var mergedSources []schema.AtmosVendorSource
	for _, imp := range imports {
		if slices.Contains(allImports, imp) {
			return nil, nil, fmt.Errorf(
				"%w '%s' in the vendor config file '%s'. It was already imported in the import chain",
				ErrDuplicateImport,
				displayPath(imp),
				displayPath(vendorConfigFile),
			)
		}

		allImports = append(allImports, imp)

		vendorConfig, _, _, err := ReadAndProcessVendorConfigFile(atmosConfig, imp, false)
		if err != nil {
			return nil, nil, err
		}

		if slices.Contains(vendorConfig.Spec.Imports, imp) {
			return nil, nil, fmt.Errorf("%w file '%s'", ErrVendorConfigSelfImport, displayPath(imp))
		}

		if len(vendorConfig.Spec.Sources) == 0 && len(vendorConfig.Spec.Imports) == 0 {
			return nil, nil, fmt.Errorf("%w '%s'", ErrMissingVendorConfigDefinition, displayPath(imp))
		}

		mergedSources, allImports, err = ProcessVendorImports(atmosConfig, imp, vendorConfig.Spec.Imports, mergedSources, allImports)
		if err != nil {
			return nil, nil, err
		}

		// Each source already records the manifest file it was read from (see
		// mergeVendorConfigFiles), which is more precise than the import path when the import names
		// a directory of manifests, and doesn't overwrite a `file` the source declares itself.
		mergedSources = append(mergedSources, vendorConfig.Spec.Sources...)
	}

	return append(mergedSources, sources...), allImports, nil
}

func logInitialMessage(vendorConfigFileName string, tags []string, targetBasePath string) {
	logMessage := fmt.Sprintf("Vendoring from `%s`", displayPath(vendorConfigFileName))
	if len(tags) > 0 {
		logMessage = fmt.Sprintf("%s for tags {%s}", logMessage, strings.Join(tags, ", "))
	}
	ui.Info(logMessage)

	// Say once per run where relative targets land, but only when that is not the manifest's own
	// directory — i.e. only when `vendor.base_path` puts the manifest somewhere other than the
	// Atmos base path. Projects upgrading into this behavior have their vendored artifacts move,
	// and the previous tree is left in place rather than cleaned up, so without a line here the
	// only evidence is a large unexplained diff.
	if manifestDir := filepath.Dir(vendorConfigFileName); targetBasePath != "" && targetBasePath != manifestDir {
		ui.Info(fmt.Sprintf(
			"Relative targets resolve against the Atmos base path '%s', not the manifest directory '%s'",
			displayPath(targetBasePath), displayPath(manifestDir),
		))
	}
}

func validateSourceFields(s *schema.AtmosVendorSource, vendorConfigFileName string) error {
	// Ensure necessary fields are present
	if s.File == "" {
		s.File = vendorConfigFileName
	}
	if s.Source == "" {
		return fmt.Errorf("%w `%s`", ErrSourceMissing, displayPath(s.File))
	}
	if len(s.Targets) == 0 {
		return fmt.Errorf("%w for source '%s' in file '%s'", ErrTargetsMissing, s.Source, displayPath(s.File))
	}
	if err := version.ValidateVersionRangeConstraints(s.Version, s.Constraints); err != nil {
		return err
	}
	return nil
}

// shouldSkipSource reports whether s should be skipped for the given --component/--tags filter --
// the inverse of vendoring.MatchesComponentTags, the shared component-exact/tags-any matcher also
// used by `vendor update` (pkg/vendoring/update.go's sourceMatchesFilter), so the two commands don't
// hand-maintain independent copies of the same filter logic.
func shouldSkipSource(s *schema.AtmosVendorSource, component string, tags []string) bool {
	return !vendoring.MatchesComponentTags(s, component, tags)
}

// normalizeVendorURI normalizes vendor source URIs to handle all patterns consistently.
// Delegates to pkg/vendor for the shared implementation.
func normalizeVendorURI(uri string) string {
	return vendor.NormalizeURI(uri)
}

// generateSkipFunction creates a function that determines whether to skip files during copying.
// Delegates to pkg/vendor for the shared implementation.
func generateSkipFunction(tempDir string, s *schema.AtmosVendorSource) func(os.FileInfo, string, string) (bool, error) {
	return vendor.CreateSkipFunc(tempDir, s.IncludedPaths, s.ExcludedPaths)
}

// shouldExcludeFile checks if the file matches any of the excluded patterns.
// Delegates to pkg/vendor for the shared implementation.
func shouldExcludeFile(src string, excludedPaths []string, trimmedSrc string) (bool, error) {
	return vendor.ShouldExcludeFile(excludedPaths, trimmedSrc)
}
