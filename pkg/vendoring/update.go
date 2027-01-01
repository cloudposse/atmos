package vendoring

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui/batch"
	"github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring/version"
)

// listTagsTimeout bounds a single remote tag listing.
const listTagsTimeout = 30 * time.Second

// UpdateStatus enumerates the outcome for a single source in an update run.
type UpdateStatus string

const (
	// StatusUpdated means the source's version was (or would be) changed.
	StatusUpdated UpdateStatus = "updated"
	// StatusUpToDate means the source already pins the latest allowed version.
	StatusUpToDate UpdateStatus = "up-to-date"
	// StatusSkipped means the source was not checked (templated, non-Git, etc.).
	StatusSkipped UpdateStatus = "skipped"
	// StatusFailed means the source could not be checked or updated because of a hard error.
	StatusFailed UpdateStatus = "failed"
)

// SourceUpdateResult is the per-source outcome of an update run.
type SourceUpdateResult struct {
	File           string
	Component      string
	CurrentVersion string
	LatestVersion  string
	Status         UpdateStatus
	Reason         string // Populated for StatusSkipped and StatusFailed.
	// Archived reports whether the source's upstream Git repository is archived (GitHub sources
	// only; best-effort). This is orthogonal to Status: a component can be both StatusUpToDate
	// and Archived at the same time, so it's a separate field rather than another UpdateStatus
	// value.
	Archived bool
	// ComponentType is the component type ("terraform", "helmfile", "packer") this result was
	// resolved under, populated only for component.yaml-declared sources (ResolvedSource.ComponentType;
	// see updateResolvedSource). Empty for vendor.yaml-declared sources, which don't carry a single
	// type the same way (each source's own Targets can point anywhere). Used by
	// cmd/vendor/update.go's partitionPullResults/partitionReportResults to group a repo-wide
	// "--pull" batch by type, since a component-manifest sweep (DiscoverAllComponentManifests) can
	// mix types in one report.
	ComponentType string
	// Declared is the vendor manifest source this result was computed from, with the base path the
	// active edition applies. A pull that follows the update compares its plan with it (see
	// CheckPlannedSources). Nil for component.yaml-declared sources.
	Declared *schema.AtmosVendorSource `json:"-" yaml:"-"`
}

// UpdateReport summarizes an update run.
type UpdateReport struct {
	Results []SourceUpdateResult
}

// UpdatedCount returns how many sources were (or would be) updated.
func (r *UpdateReport) UpdatedCount() int {
	defer perf.Track(nil, "vendoring.UpdateReport.UpdatedCount")()

	n := 0
	for _, res := range r.Results {
		if res.Status == StatusUpdated {
			n++
		}
	}
	return n
}

// UpdateParams configures an update run.
type UpdateParams struct {
	MaxConcurrency int
	OnEvent        batch.Observer
	// VendorFiles are the physical manifest files to process (a vendor.yaml plus
	// any imported files). Edits are applied to the file that declares each source.
	VendorFiles []string
	// ExtraSources are additional already-resolved sources to check/update alongside
	// VendorFiles — used by the opt-in --component-manifests sweep to fold in
	// component.yaml-only components. A component name already present in VendorFiles'
	// sources takes precedence (vendor.yaml wins) and its ExtraSources entry, if any, is
	// skipped.
	ExtraSources []*ResolvedSource
	// Component, when set, restricts updates to that component.
	Component string
	// Tags, when set, restricts updates to sources carrying any of these tags.
	Tags []string
	// Type, when set, restricts updates to sources targeting components of this type.
	Type string
	// DryRun reports what would change without writing files.
	DryRun bool
	// Lister lists remote tags; defaults to version.DefaultLister when nil.
	Lister version.RemoteLister
	// VersionSetter, when set, replaces SetComponentVersion for persisting a resolved
	// version. Component-manifest (component.yaml) sources need spec.source.version
	// instead of vendor.yaml's spec.sources[i].version. Defaults to SetComponentVersion.
	VersionSetter func(file, component, version string) error
	// OnProgress, when set, is called immediately before each source that passes the
	// component/tag/type filters is checked against the remote, reporting the source's
	// component name along with its 1-based position and the total number of sources
	// that will be checked. Used to drive a live "Checking <component>..." progress
	// indicator during what is otherwise a sequence of blocking network calls.
	OnProgress func(component string, index, total int)
	// ArchivedChecker checks whether a source's upstream Git repository is archived; defaults
	// to DefaultArchivedChecker when nil. The check is best-effort and non-fatal: an error here
	// never fails the overall update/check for a source, it only leaves Archived false.
	ArchivedChecker ArchivedChecker
	// RenderTarget, when set, renders each target path before the --type filter matches it, so a
	// template that renders to an absolute path is matched where `atmos vendor pull` places it.
	// A target whose template fails to render is matched as written. One whose version range cannot
	// be resolved (ErrVendorTargetVersionUnresolved) reports its source as failed.
	RenderTarget TargetRenderer
	// TargetAnchor, when set, is the directory relative targets of VendorFiles are placed under, as
	// `atmos vendor pull` resolves it (see vendor.FilterTargetAnchor), so the --type filter matches
	// where they land. Sources from other files (component.yaml) already name their full target.
	TargetAnchor string
	// renderTarget is RenderTarget with each result kept for the rest of the update, so selection,
	// progress and the worker make the same filter decision. Set on the invocation's own copy.
	renderTarget TargetRenderer
	// ignoreTargetBasePath is set from the active edition (see vendor.TargetBasePathEnabled) when an
	// update starts, so the --type filter matches targets the same way `atmos vendor pull` places them.
	ignoreTargetBasePath bool
}

// forInvocation returns the copy of params one update runs with: it records whether the active
// edition ignores `spec.settings.base_path` (a nil configuration selects the current behavior) and
// starts a fresh render cache, kept by a nested call, so reused params never carry state into the
// next update.
func (params *UpdateParams) forInvocation(atmosConfig *schema.AtmosConfiguration) (*UpdateParams, error) {
	enabled, err := vendor.TargetBasePathEnabled(atmosConfig)
	if err != nil {
		return nil, err
	}
	local := *params
	local.ignoreTargetBasePath = !enabled
	if local.renderTarget == nil {
		local.renderTarget = memoizeTargetRenderer(local.RenderTarget)
	}
	return &local, nil
}

// targetRenderer returns the renderer the --type filter uses: the one kept for this update when
// it has started, else RenderTarget.
func (params *UpdateParams) targetRenderer() TargetRenderer {
	if params.renderTarget != nil {
		return params.renderTarget
	}
	return params.RenderTarget
}

// targetRenderKey identifies a target by what its rendering depends on.
type targetRenderKey struct {
	component, source, version, targetVersion, path string
	index                                           int
}

type targetRenderResult struct {
	path string
	err  error
}

// memoizeTargetRenderer returns render with the first result for each target kept, so a tag pushed
// during the update cannot change a decision already made and a range is resolved only once.
func memoizeTargetRenderer(render TargetRenderer) TargetRenderer {
	if render == nil {
		return nil
	}
	var results sync.Map
	return func(src *schema.AtmosVendorSource, index int) (string, error) {
		target := src.Targets[index]
		key := targetRenderKey{
			component: src.Component, source: src.Source, version: src.Version,
			targetVersion: target.Version, path: target.Path, index: index,
		}
		if kept, ok := results.Load(key); ok {
			result := kept.(targetRenderResult)
			return result.path, result.err
		}
		path, err := render(src, index)
		kept, _ := results.LoadOrStore(key, targetRenderResult{path: path, err: err})
		result := kept.(targetRenderResult)
		return result.path, result.err
	}
}

// Update checks each Git-backed source for a newer allowed version and updates
// the version field in place (preserving comments, anchors, and templates),
// unless DryRun is set. Non-Git and templated-version sources are skipped.
func Update(atmosConfig *schema.AtmosConfiguration, params *UpdateParams) (*UpdateReport, error) {
	defer perf.Track(atmosConfig, "vendoring.Update")()

	return UpdateContext(context.Background(), atmosConfig, params)
}

// UpdateContext checks independent sources concurrently and writes versions in declaration order.
func UpdateContext(ctx context.Context, atmosConfig *schema.AtmosConfiguration, params *UpdateParams) (*UpdateReport, error) {
	defer perf.Track(atmosConfig, "vendoring.UpdateContext")()
	params, err := params.forInvocation(atmosConfig)
	if err != nil {
		return nil, err
	}
	fileSources, err := loadVendorFileSources(params.VendorFiles)
	if err != nil {
		return nil, err
	}
	var sources []*ResolvedSource
	seen := map[string]bool{}
	for _, fs := range fileSources {
		for i := range fs.sources {
			src := &fs.sources[i]
			seen[src.Component] = true
			sources = append(sources, &ResolvedSource{File: fs.file, Source: src})
		}
	}
	for _, ex := range params.ExtraSources {
		if !seen[ex.Source.Component] {
			sources = append(sources, ex)
		}
	}
	return UpdateSourcesContext(ctx, atmosConfig, sources, params)
}

// vendorFileSources pairs a manifest file with the sources it declares.
type vendorFileSources struct {
	file    string
	sources []schema.AtmosVendorSource
}

// loadVendorFileSources reads every VendorFiles entry once, up front.
func loadVendorFileSources(files []string) ([]vendorFileSources, error) {
	loaded := make([]vendorFileSources, 0, len(files))
	for _, file := range files {
		sources, err := readVendorSources(file)
		if err != nil {
			return nil, err
		}
		loaded = append(loaded, vendorFileSources{file: file, sources: sources})
	}
	return loaded, nil
}

// UpdateResolved evaluates and, unless DryRun, updates a single already-resolved component source
// (from ResolveComponentSource). Used for --component, which may resolve to either a vendor.yaml
// source or a component.yaml fallback; auto-selects the component.yaml VersionSetter when
// resolved.FromComponentManifest and the caller didn't already set one.
func UpdateResolved(resolved *ResolvedSource, params *UpdateParams) (*UpdateReport, error) {
	defer perf.Track(nil, "vendoring.UpdateResolved")()

	return UpdateSourcesContext(context.Background(), nil, []*ResolvedSource{resolved}, params)
}

// updateResolvedSource applies a component-manifest-flavored VersionSetter default (unless the
// caller already set one) and delegates to checkAndUpdateSource.
func updateResolvedSource(resolved *ResolvedSource, params *UpdateParams, lister version.RemoteLister) (*SourceUpdateResult, error) {
	p := *params
	if resolved.FromComponentManifest && p.VersionSetter == nil {
		p.VersionSetter = func(file, _, ver string) error { return SetComponentManifestVersion(file, ver) }
	}
	return checkAndUpdateSource(resolved.File, resolved.Source, resolved.ComponentType, &p, lister)
}

// checkAndUpdateSource evaluates one source and, unless DryRun, applies the update. ComponentType
// is recorded on the result as-is (empty for vendor.yaml-declared sources; see
// SourceUpdateResult.ComponentType's doc comment) and otherwise has no bearing on the check itself.
// Returns nil when the source is filtered out.
func checkAndUpdateSource(file string, src *schema.AtmosVendorSource, componentType string, params *UpdateParams, lister version.RemoteLister) (*SourceUpdateResult, error) {
	return checkAndUpdateSourceContext(context.Background(), &sourceCheck{file: file, src: src, componentType: componentType, params: params, lister: lister})
}

type sourceCheck struct {
	file          string
	src           *schema.AtmosVendorSource
	componentType string
	params        *UpdateParams
	lister        version.RemoteLister
}

func checkAndUpdateSourceContext(ctx context.Context, check *sourceCheck) (*SourceUpdateResult, error) {
	file, src, componentType, params, lister := check.file, check.src, check.componentType, check.params, check.lister
	matches, err := sourceMatchesFilter(file, src, params)
	if err == nil && !matches {
		return nil, nil
	}

	res := &SourceUpdateResult{File: file, Component: src.Component, CurrentVersion: src.Version, ComponentType: componentType}
	if componentType == "" {
		res.Declared = declaredSource(src, params.ignoreTargetBasePath)
	}
	if err != nil {
		res.Status, res.Reason = StatusFailed, err.Error()
		return res, vendorUpdateError(src.Component, err)
	}

	if reason := skipReason(src); reason != "" {
		res.Status, res.Reason = StatusSkipped, reason
		return res, nil
	}

	// Archived-ness is orthogonal to the version-check outcome below (a component can be both
	// up to date and archived upstream), so it's computed once here and applies to every branch,
	// including the StatusFailed early return.
	res.Archived = checkArchivedContext(ctx, src, params.ArchivedChecker)

	latest, err := resolveLatestContext(ctx, src, lister)
	if err != nil {
		res.Status, res.Reason = StatusFailed, err.Error()
		return res, vendorUpdateError(src.Component, err)
	}
	res.LatestVersion = latest

	if !isNewer(src.Version, latest) {
		res.Status = StatusUpToDate
		return res, nil
	}

	res.Status = StatusUpdated
	if !params.DryRun {
		setter := params.VersionSetter
		if setter == nil {
			setter = SetComponentVersion
		}
		if err := setter(file, src.Component, latest); err != nil {
			res.Status, res.Reason = StatusFailed, err.Error()
			return res, vendorUpdateError(src.Component, err)
		}
	}
	return res, nil
}

func vendorUpdateError(component string, err error) error {
	return errors.Join(errUtils.ErrVendorUpdateFailed, fmt.Errorf("component %q: %w", component, err))
}

// skipReason returns a non-empty reason when a source must not be version-checked.
func skipReason(src *schema.AtmosVendorSource) string {
	switch {
	case src.Version == "":
		return "no version pinned"
	case version.IsTemplatedVersion(src.Version):
		return "templated version"
	case !version.IsGitSource(src.Source):
		return "non-Git source not supported"
	default:
		return ""
	}
}

// resolveLatestContext lists remote tags and applies the source constraints.
func resolveLatestContext(parent context.Context, src *schema.AtmosVendorSource, lister version.RemoteLister) (string, error) {
	ctx, cancel := context.WithTimeout(parent, listTagsTimeout)
	defer cancel()

	gitURI := version.ExtractGitURI(src.Source)
	tags, err := lister.ListTags(ctx, gitURI)
	if err != nil {
		return "", err
	}
	return version.ResolveVersionConstraints(tags, src.Constraints)
}

// isNewer reports whether latest is a strictly higher semver than current. When
// either side is not semver, it falls back to a simple string inequality so
// commit-pinned or non-semver tags still surface as changes.
func isNewer(current, latest string) bool {
	cv, cErr := version.ParseSemVer(current)
	lv, lErr := version.ParseSemVer(latest)
	if cErr == nil && lErr == nil {
		return lv.GreaterThan(cv)
	}
	return latest != "" && latest != current
}

// MatchesComponentTags reports whether src matches an explicit --component name (exact) and/or
// --tags filter (any), the AND-of-both-when-both-given semantics `vendor update` and `vendor pull`
// both apply against a vendor.yaml source. Exported so internal/exec's shouldSkipSource (pull) can
// share this instead of hand-maintaining its own copy -- previously the two were independently
// implemented, near-identical functions.
func MatchesComponentTags(src *schema.AtmosVendorSource, component string, tags []string) bool {
	defer perf.Track(nil, "vendoring.MatchesComponentTags")()

	if component != "" && src.Component != component {
		return false
	}
	if len(tags) == 0 {
		return true
	}
	for _, want := range tags {
		for _, have := range src.Tags {
			if want == have {
				return true
			}
		}
	}
	return false
}

// sourceMatchesFilter applies the component, tags, and type filters to src, declared in file. It
// returns an error when the type filter cannot tell where a target of src lands.
func sourceMatchesFilter(file string, src *schema.AtmosVendorSource, params *UpdateParams) (bool, error) {
	if !MatchesComponentTags(src, params.Component, params.Tags) {
		return false, nil
	}
	if params.Type == "" {
		return true, nil
	}
	filter := typeFilter{componentType: params.Type, ignoreTargetBasePath: params.ignoreTargetBasePath, render: params.targetRenderer()}
	if slices.Contains(params.VendorFiles, file) {
		filter.anchor = params.TargetAnchor
	}
	return sourceTargetsType(src, &filter)
}

// typeFilter is how the --type filter matches a source's targets.
type typeFilter struct {
	componentType        string
	ignoreTargetBasePath bool
	render               TargetRenderer
	// anchor is the directory relative targets are placed under; empty when targets name it.
	anchor string
}

// TargetRenderer renders the path of src.Targets[index] the way `atmos vendor pull` does.
type TargetRenderer func(src *schema.AtmosVendorSource, index int) (string, error)

// sourceTargetsType reports whether any target of src lands under components/<type>. A relative
// target is matched as placed under the manifest's `spec.settings.base_path` (unless the active
// edition ignores that setting) and under the filter's anchor. Targets are rendered first when the
// filter has a renderer. When no target matches and the version range of one cannot be resolved, that
// error is returned instead of reporting the source as outside the type.
func sourceTargetsType(src *schema.AtmosVendorSource, filter *typeFilter) (bool, error) {
	basePath := src.TargetBasePath
	if filter.ignoreTargetBasePath {
		basePath = ""
	}
	var unresolved error
	for i := range src.Targets {
		rendered, err := renderedTargetPath(src, i, filter.render)
		if err != nil {
			unresolved = errors.Join(unresolved, err)
			continue
		}
		target := vendor.TargetDisplayPath(basePath, rendered)
		if filter.anchor != "" && !filepath.IsAbs(target) {
			target = filepath.ToSlash(filepath.Join(filter.anchor, target))
		}
		if targetPathMatchesType(target, filter.componentType) {
			return true, nil
		}
	}
	return false, unresolved
}

// renderedTargetPath returns the target path rendered with render, or as written when render is nil
// or the template fails. An unresolved version range is returned as an error: the path is unknown.
func renderedTargetPath(src *schema.AtmosVendorSource, index int, render TargetRenderer) (string, error) {
	target := src.Targets[index].Path
	if render == nil {
		return target, nil
	}
	rendered, err := render(src, index)
	if errors.Is(err, errUtils.ErrVendorTargetVersionUnresolved) {
		return "", err
	}
	if err != nil {
		log.Debug("Cannot render the vendor target for the type filter", "component", src.Component, "target", target, "error", err)
		return target, nil
	}
	return rendered, nil
}

func targetPathMatchesType(targetPath string, componentType string) bool {
	parts := strings.Split(path.Clean(strings.ReplaceAll(targetPath, "\\", "/")), "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "components" && parts[i+1] == componentType {
			return true
		}
	}
	return false
}
