package vendor

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// TargetBasePathBehavior is the edition behavior key for `spec.settings.base_path` in vendor
// manifests. Projects pinned to an earlier edition keep ignoring the setting, as earlier releases
// did, so a manifest that already carries it does not move its vendored files on upgrade.
const TargetBasePathBehavior = "vendor.target_base_path"

// ManifestTargetBasePath returns the trimmed `spec.settings.base_path` of a vendor manifest, or ""
// when the manifest does not set it.
func ManifestTargetBasePath(spec *schema.AtmosVendorSpec) string {
	if spec == nil || spec.Settings == nil {
		return ""
	}
	return strings.TrimSpace(spec.Settings.BasePath)
}

// SetSourceTargetBasePath records the declaring manifest's `spec.settings.base_path` on each of its
// sources, so the setting follows them after imported manifests are merged into one list.
func SetSourceTargetBasePath(sources []schema.AtmosVendorSource, basePath, manifestFile string) {
	for i := range sources {
		sources[i].TargetBasePath = basePath
		sources[i].TargetBasePathManifest = ""
		if basePath != "" {
			sources[i].TargetBasePathManifest = manifestFile
		}
	}
}

// TargetBasePathEnabled reports whether the active edition places relative targets under
// `spec.settings.base_path`. Unpinned projects get the new behavior. A malformed pin is returned
// as an error rather than silently selecting either behavior.
func TargetBasePathEnabled(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, TargetBasePathBehavior)
}

// ApplyTargetBasePathEdition keeps `spec.settings.base_path` on the sources when the active edition
// supports it. Otherwise it clears the setting from every source and warns once per manifest that
// sets it, naming the manifest, so the project knows the setting is ignored until it updates its
// edition.
func ApplyTargetBasePathEdition(atmosConfig *schema.AtmosConfiguration, sources []schema.AtmosVendorSource) error {
	defer perf.Track(atmosConfig, "vendor.ApplyTargetBasePathEdition")()

	enabled, err := TargetBasePathEnabled(atmosConfig)
	if err != nil {
		return err
	}
	if enabled {
		return nil
	}
	WarnTargetBasePathIgnored(IgnoreTargetBasePaths(sources))
	return nil
}

// warnedTargetBasePathManifests records the manifests already warned about in this process, so a
// command that loads a manifest more than once (an update with a discovery pass, an update and then
// a pull) warns about it only once.
var warnedTargetBasePathManifests sync.Map

// WarnTargetBasePathIgnored warns once per manifest and process that its `spec.settings.base_path`
// is ignored because the project's edition is earlier than the change that supports it.
func WarnTargetBasePathIgnored(manifests []string) {
	for _, manifest := range manifests {
		if _, warned := warnedTargetBasePathManifests.LoadOrStore(manifest, true); warned {
			continue
		}
		ui.Warningf("`spec.settings.base_path` in `%s` is ignored: the project's `edition` is earlier than the change "+
			"that supports it. Set `edition` to `%s` or later to place relative targets under it.",
			manifest, targetBasePathEditionDate())
	}
}

// IgnoreTargetBasePaths clears `spec.settings.base_path` from every source and returns, sorted and
// without duplicates, the manifests that set it.
func IgnoreTargetBasePaths(sources []schema.AtmosVendorSource) []string {
	var manifests []string
	for i := range sources {
		if sources[i].TargetBasePath != "" && !slices.Contains(manifests, sources[i].TargetBasePathManifest) {
			manifests = append(manifests, sources[i].TargetBasePathManifest)
		}
		sources[i].TargetBasePath = ""
		sources[i].TargetBasePathManifest = ""
	}
	slices.Sort(manifests)
	return manifests
}

// targetBasePathEditionDate returns the journal date of the TargetBasePathBehavior transition.
func targetBasePathEditionDate() string {
	for _, entry := range edition.Journal() {
		if entry.Key == TargetBasePathBehavior && entry.Kind == edition.KindBehavior {
			return entry.Date
		}
	}
	return ""
}

// ResolveSourceTargetPath resolves a templated target of a source. An absolute target is honored
// as-is. A relative target is placed under the source's `spec.settings.base_path` when its manifest
// sets one: a relative base_path is resolved against targetBasePath (where relative targets resolve
// without it, see ResolveTargetBasePath), and an absolute one is used as-is.
func ResolveSourceTargetPath(targetBasePath, sourceTargetBasePath, target string) string {
	if filepath.IsAbs(target) || sourceTargetBasePath == "" {
		return ResolveTargetPath(targetBasePath, target)
	}
	return ResolveTargetPath(ResolveTargetPath(targetBasePath, sourceTargetBasePath), target)
}

// TargetDisplayPath returns a relative target as it is placed under the source's
// `spec.settings.base_path`, for listings and filters that show or match target paths without
// resolving them against the project. Absolute targets and sources without the setting are
// returned unchanged.
func TargetDisplayPath(sourceTargetBasePath, target string) string {
	if sourceTargetBasePath == "" || filepath.IsAbs(target) {
		return target
	}
	return filepath.ToSlash(filepath.Join(sourceTargetBasePath, target))
}
