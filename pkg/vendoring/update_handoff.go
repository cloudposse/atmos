package vendoring

import (
	"fmt"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// declaredSource returns a copy of src as `atmos vendor pull` plans it: without its base path when
// the active edition ignores the setting.
func declaredSource(src *schema.AtmosVendorSource, ignoreTargetBasePath bool) *schema.AtmosVendorSource {
	declared := *src
	if ignoreTargetBasePath {
		declared.TargetBasePath = ""
	}
	return &declared
}

// CheckPlannedSources verifies that a pull following an update installs what the update checked.
// The pull reads the manifest again after the update releases its lock, so an edit made in between,
// or a pull that reads another manifest, can plan a different source under the same component name.
// Planned holds the source of each planned package, one per target.
func (r *SourceUpdateResult) CheckPlannedSources(planned []schema.AtmosVendorSource) error {
	defer perf.Track(nil, "vendoring.SourceUpdateResult.CheckPlannedSources")()

	if r.Declared == nil {
		return nil
	}
	want := *r.Declared
	if r.Status == StatusUpdated {
		want.Version = r.LatestVersion
	}
	matches := len(planned) == len(want.Targets)
	for i := range planned {
		matches = matches && sameInstall(&planned[i], &want)
	}
	if matches {
		return nil
	}
	return fmt.Errorf("%w: component %q in %q; nothing was pulled, review the manifest and run `atmos vendor pull`",
		errUtils.ErrVendorSourceChanged, r.Component, r.File)
}

// sameInstall reports whether two declarations install the same version of the same source to the
// same targets.
func sameInstall(a, b *schema.AtmosVendorSource) bool {
	return a.Source == b.Source && a.Version == b.Version && a.TargetBasePath == b.TargetBasePath && slices.Equal(a.Targets, b.Targets)
}
