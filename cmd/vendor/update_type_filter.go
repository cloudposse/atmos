package vendor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/schema"
	pkgvendor "github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
	"github.com/cloudposse/atmos/pkg/vendoring/lockfile"
	"github.com/cloudposse/atmos/pkg/vendoring/version"
)

// typeFilterAnchor returns the directory the --type filter places relative targets of the vendor
// manifest under, as pull does; "" when there is no type filter or no manifest.
func typeFilterAnchor(config *schema.AtmosConfiguration, updateType, vendorFile string, hasVendorFile bool) (string, error) {
	if updateType == "" || !hasVendorFile {
		return "", nil
	}
	return pkgvendor.FilterTargetAnchor(config, vendorFile)
}

// typeFilterRenderer returns the renderer a --type update matches targets with; nil without a type
// filter. It reads vendor.lock.yaml once: an unreadable lock fails the update before it starts, and
// a later change to the file cannot affect the filter.
func typeFilterRenderer(ctx context.Context, config *schema.AtmosConfiguration, updateType string, refreshLock bool) (vendoring.TargetRenderer, error) {
	if updateType == "" {
		return nil, nil
	}
	lock, err := lockfile.Load(config)
	if err != nil {
		return nil, err
	}
	return vendorTargetRenderer(ctx, &targetRendererParams{config: config, lock: lock, refreshLock: refreshLock}), nil
}

// targetRendererParams configures vendorTargetRenderer.
type targetRendererParams struct {
	config *schema.AtmosConfiguration
	lock   *lockfile.LockFile
	// refreshLock resolves ranges again, as a pull with --refresh-lock does.
	refreshLock bool
	// lister lists remote tags; nil uses version.DefaultLister.
	lister version.RemoteLister
}

// vendorTargetRenderer renders a target path with the template data `atmos vendor pull` uses, so
// the --type filter matches where the target lands. A version range is replaced by the version a
// pull locked for it, or else by the one a pull would resolve now; the lock is never written. A
// range that cannot be resolved returns ErrVendorTargetVersionUnresolved.
func vendorTargetRenderer(ctx context.Context, p *targetRendererParams) vendoring.TargetRenderer {
	return func(src *schema.AtmosVendorSource, index int) (string, error) {
		target := src.Targets[index]
		if !strings.Contains(target.Path, "{{") {
			return target.Path, nil
		}
		in := &install.ResolveEffectiveVersionInputs{
			AtmosConfig: p.config, Name: src.Component, Source: src.Source, RawVersion: src.Version,
			Constraints: src.Constraints, RefreshLock: p.refreshLock, Lister: p.lister,
		}
		if target.Version != "" {
			in.RawVersion = target.Version
			in.Discriminator = fmt.Sprintf("target-%d", index)
		}
		resolved, err := install.PreviewEffectiveVersion(ctx, p.lock, in)
		if errors.Is(err, install.ErrVersionRangeRequiresGitSource) {
			// Neither update nor pull supports this source, so it is matched as written and skipped.
			return "", err
		}
		if err != nil {
			return "", fmt.Errorf("%w: target %q, version %q: %w", errUtils.ErrVendorTargetVersionUnresolved, target.Path, in.RawVersion, err)
		}
		return renderVendorTarget(p.config, src.Component, resolved, target.Path)
	}
}

// renderVendorTarget renders a target path with the template data `atmos vendor pull` uses.
func renderVendorTarget(config *schema.AtmosConfiguration, component, version, path string) (string, error) {
	data := struct{ Component, Version string }{Component: component, Version: version}
	return e.ProcessTmpl(config, "vendor-target", path, data, false)
}
