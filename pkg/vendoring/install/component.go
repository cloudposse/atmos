package install

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	cp "github.com/otiai10/copy"

	"github.com/cloudposse/atmos/pkg/downloader"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring/lockfile"
)

// componentVendorInstaller installs a component.yaml's component or one of its mixins: fetch (via
// fetchToTempDir), copy to the component directory (vendor.CopyToTarget for a component, or a
// whole-tempDir copy for a mixin -- see install below), then record a vendor.lock.yaml receipt.
type componentVendorInstaller struct {
	srcURI        string
	name          string
	componentPath string
	localFile     bool
	pType         PkgType
	version       string
	rawVersion    string
	spec          *schema.VendorComponentSpec
	mixin         bool
	mixinFile     string
}

// ComponentPackageParams are the fields NewComponentVendorPackage needs to build a component.yaml
// component or mixin's VendorPackage. A struct rather than positional parameters: Options Pattern
// (CLAUDE.md) applies once a constructor has more than four parameters.
type ComponentPackageParams struct {
	Name              string
	URI               string
	ComponentPath     string
	Version           string
	RawVersion        string
	PkgType           PkgType
	SourceIsLocalFile bool
	Spec              *schema.VendorComponentSpec
	IsMixin           bool
	MixinFilename     string
}

// NewComponentVendorPackage builds a VendorPackage for a component.yaml's component (IsMixin
// false) or one of its mixins (IsMixin true, MixinFilename set).
func NewComponentVendorPackage(params *ComponentPackageParams) VendorPackage {
	defer perf.Track(nil, "install.NewComponentVendorPackage")()

	return VendorPackage{
		Name:       params.Name,
		Version:    params.Version,
		RawVersion: params.RawVersion,
		installer: &componentVendorInstaller{
			srcURI:        params.URI,
			name:          params.Name,
			componentPath: params.ComponentPath,
			localFile:     params.SourceIsLocalFile,
			pType:         params.PkgType,
			version:       params.Version,
			rawVersion:    params.RawVersion,
			spec:          params.Spec,
			mixin:         params.IsMixin,
			mixinFile:     params.MixinFilename,
		},
	}
}

func (p *componentVendorInstaller) install(ctx context.Context, tempDir string, atmosConfig *schema.AtmosConfiguration) error {
	if p.mixin {
		return p.installMixin(ctx, tempDir, atmosConfig)
	}
	return p.installComponent(ctx, tempDir, atmosConfig)
}

func (p *componentVendorInstaller) prepare(ctx context.Context, tempDir string, config *schema.AtmosConfiguration, progress preparationProgress) (*PreparedPackage, error) {
	if p.mixin {
		return p.prepareMixin(ctx, tempDir, config, progress)
	}
	return p.prepareComponent(ctx, tempDir, config, progress)
}

func (p *componentVendorInstaller) installComponent(ctx context.Context, tempDir string, atmosConfig *schema.AtmosConfiguration) error {
	prepared, err := p.prepareComponent(ctx, tempDir, atmosConfig, preparationProgress{})
	if err != nil {
		return err
	}
	return prepared.Materialize(ctx, atmosConfig)
}

func (p *componentVendorInstaller) prepareComponent(ctx context.Context, tempDir string, atmosConfig *schema.AtmosConfiguration, progress preparationProgress) (*PreparedPackage, error) {
	fetchedDir, metadata, err := fetchToTempDir(ctx, atmosConfig, p.srcURI, p.pType, tempDir, fetchOptions{
		Progress: progress.bytes, OnRetry: progress.retry,
		ClientMode: downloader.ClientModeAny,
		// component.yaml's remote sources (unlike vendor.yaml's) join tempDir with the
		// sanitized source filename before fetching -- installComponent's pre-unification
		// behavior, preserved here exactly.
		JoinSanitizedFilename: true,
		SourceIsLocalFile:     p.localFile,
		Retry:                 p.retry(),
	})
	if err != nil {
		return nil, err
	}

	progress.preparing()
	recordOpts := lockfile.RecordOptions{
		IncludedPaths: p.includedPaths(),
		ExcludedPaths: p.excludedPaths(),
		HTTPMetadata:  metadata,
	}
	if p.rawVersion != "" {
		recordOpts.VersionConstraint = p.rawVersion
		recordOpts.ResolvedVersion = p.version
	}
	recordTarget := lockfile.RecordTarget{
		Kind:           p.pType.String(),
		Name:           p.name,
		TempDir:        fetchedDir,
		Path:           p.componentPath,
		DeclaredSource: lockDeclaredSource(p.pType, p.srcURI),
	}
	receipt, err := lockfile.PrepareRecord(ctx, atmosConfig, recordTarget, recordOpts)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRecordComponentVendorLock, err)
	}
	return &PreparedPackage{receipt: receipt, copyFiles: func() error {
		if err := vendor.CopyToTarget(fetchedDir, p.componentPath, vendor.CopyOptions{
			IncludedPaths: p.includedPaths(),
			ExcludedPaths: p.excludedPaths(),
		}); err != nil {
			return fmt.Errorf("%w %s: %w", ErrCopyPackage, p.name, err)
		}

		return nil
	}}, nil
}

func (p *componentVendorInstaller) installMixin(ctx context.Context, tempDir string, atmosConfig *schema.AtmosConfiguration) error {
	prepared, err := p.prepareMixin(ctx, tempDir, atmosConfig, preparationProgress{})
	if err != nil {
		return err
	}
	return prepared.Materialize(ctx, atmosConfig)
}

func (p *componentVendorInstaller) prepareMixin(ctx context.Context, tempDir string, atmosConfig *schema.AtmosConfiguration, progress preparationProgress) (*PreparedPackage, error) {
	if p.pType == PkgTypeLocal && p.srcURI == "" {
		return nil, ErrMixinEmpty
	}
	// A remote or local fetch writes to tempDir/<mixinFile>, and a retried fetch removes what a failed
	// attempt left there. Keep both inside the private staging directory: a filename such as
	// "../context.tf" would point them at a directory Atmos does not own (and was never copied into
	// the component). OCI fetches the whole image into tempDir and ignores the target, so its
	// filename is only a lock identifier and is not checked.
	var target string
	if p.pType != PkgTypeOci {
		var err error
		if target, err = mixinTarget(tempDir, p.mixinFile); err != nil {
			return nil, err
		}
	}

	// A mixin's remote or local fetch writes to tempDir/<mixinFile> (ClientModeFile for remote,
	// Target for both); OCI writes directly into tempDir. Either way the whole of tempDir -- not
	// just fetchToTempDir's returned content root -- is what gets copied to the destination below,
	// matching the pre-unification installMixin, which always copied from its own top-level tempDir.
	_, metadata, err := fetchToTempDir(ctx, atmosConfig, p.srcURI, p.pType, tempDir, fetchOptions{
		Progress: progress.bytes, OnRetry: progress.retry,
		ClientMode: downloader.ClientModeFile,
		Target:     target,
		Retry:      p.retry(),
	})
	if err != nil {
		return nil, err
	}

	progress.preparing()
	mixinRecordTarget := lockfile.RecordTarget{
		Kind:           p.pType.String(),
		Name:           p.name,
		TempDir:        tempDir,
		Path:           p.componentPath,
		DeclaredSource: lockDeclaredSource(p.pType, p.srcURI),
	}
	receipt, err := lockfile.PrepareRecord(ctx, atmosConfig, mixinRecordTarget, lockfile.RecordOptions{
		Mixin:         true,
		MixinFilename: p.mixinFile,
		HTTPMetadata:  metadata,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRecordMixinVendorLock, err)
	}
	return &PreparedPackage{receipt: receipt, copyFiles: func() error {
		copyOptions := cp.Options{
			PreserveTimes: false,
			PreserveOwner: false,
			OnSymlink:     func(string) cp.SymlinkAction { return cp.Deep },
			// If the destination already has a .git directory (from a previous vendor run), leave
			// it untouched to avoid permission errors on git packfiles, which often have
			// restrictive permissions.
			OnDirExists: func(src, dest string) cp.DirExistsAction {
				if filepath.Base(dest) == ".git" {
					return cp.Untouchable
				}
				return cp.Merge
			},
		}
		if err := cp.Copy(tempDir, p.componentPath, copyOptions); err != nil {
			return fmt.Errorf("%w %s: %w", ErrCopyPackage, p.name, err)
		}

		return nil
	}}, nil
}

// mixinTarget returns where a mixin is fetched to inside the staging directory, refusing a
// filename that resolves to the staging directory itself or outside it.
func mixinTarget(tempDir, filename string) (string, error) {
	target := filepath.Join(tempDir, filename)
	rel, err := filepath.Rel(tempDir, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrMixinFilenameOutsideComponent, filename)
	}
	return target, nil
}

func (p *componentVendorInstaller) dryRunCheck(ctx context.Context, atmosConfig *schema.AtmosConfiguration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	log.Debug("Dry-run mode: custom detection required for component (or mixin) URI", "component", p.name, "uri", p.srcURI)
	if err := detectIfNeeded(ctx, atmosConfig, p.srcURI); err != nil {
		return fmt.Errorf("%w for component %s: %w", ErrDryRunDetectionFailed, p.name, err)
	}
	return nil
}

func (p *componentVendorInstaller) isMixin() bool { return p.mixin }

// artifactID matches lockfile.Record's own writer-list computation (name alone for a component,
// name+mixin filename for a mixin), so the materialization check (isMaterialized, below) and the
// lock write (install, via lockfile.Record) always agree on the same key.
func (p *componentVendorInstaller) artifactID(atmosConfig *schema.AtmosConfiguration) (string, error) {
	writers := []string{p.name}
	if p.mixin {
		writers = append(writers, p.mixinFile)
	}
	return lockfile.ArtifactID(atmosConfig, p.pType.String(), p.componentPath, writers...)
}

// isMaterialized compares the component's own copy-filter patterns against the receipt only for a
// genuine component install. A mixin is always inventoried unfiltered (see installMixin's
// VendorInventory call and its RecordOptions, which never set IncludedPaths/ExcludedPaths), even
// though it shares the parent component.yaml's *Spec -- so p.includedPaths()/excludedPaths() would
// otherwise report every mixin as spuriously drifted whenever the component itself declares
// include/exclude patterns.
func (p *componentVendorInstaller) isMaterialized(atmosConfig *schema.AtmosConfiguration) (lockfile.MaterializationCheck, error) {
	id, err := p.artifactID(atmosConfig)
	if err != nil {
		return lockfile.MaterializationCheck{}, err
	}
	params := lockfile.MaterializationParams{
		ID:       id,
		Declared: lockDeclaredSource(p.pType, p.srcURI),
		Target:   p.componentPath,
	}
	if !p.mixin {
		params.IncludedPaths = p.includedPaths()
		params.ExcludedPaths = p.excludedPaths()
	}
	return lockfile.IsMaterialized(atmosConfig, params)
}

func (p *componentVendorInstaller) pkgType() PkgType        { return p.pType }
func (p *componentVendorInstaller) uri() string             { return p.srcURI }
func (p *componentVendorInstaller) target() string          { return p.componentPath }
func (p *componentVendorInstaller) mixinFilename() string   { return p.mixinFile }
func (p *componentVendorInstaller) sourceIsLocalFile() bool { return p.localFile }

func (p *componentVendorInstaller) retry() *schema.RetryConfig {
	if p.spec == nil {
		return nil
	}
	return p.spec.Source.Retry
}

func (p *componentVendorInstaller) includedPaths() []string {
	if p.spec == nil {
		return nil
	}
	return p.spec.Source.IncludedPaths
}

func (p *componentVendorInstaller) excludedPaths() []string {
	if p.spec == nil {
		return nil
	}
	return p.spec.Source.ExcludedPaths
}
