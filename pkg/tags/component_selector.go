package tags

import "github.com/cloudposse/atmos/pkg/perf"

// Selector matches any requested tag and all requested labels.
type Selector struct {
	Tags   []string
	Labels map[string]string
}

// matchesMetadata mirrors matchesTerraformTagsAndLabels in
// pkg/scheduler/adapters/terraform.go (tags: any-match, labels: all-match) so the
// early-skip gate here and that later post-filter can never disagree. Returns
// decidable=false when metadata.tags/metadata.labels contain an unresolved Go
// template or Atmos YAML-function marker (see SelectorUnresolved), since
// their real value cannot be determined without the full template/YAML-function
// evaluation this gate exists to avoid for out-of-scope components.
func matchesMetadata(metadata map[string]any, filterTags []string, filterLabels map[string]string, leftDelim string) (inScope bool, decidable bool) {
	if len(filterTags) == 0 && len(filterLabels) == 0 {
		return true, true
	}

	rawTags := metadata["tags"]
	rawLabels := metadata["labels"]

	if SelectorUnresolved(rawTags, leftDelim) || SelectorUnresolved(rawLabels, leftDelim) {
		return true, false
	}

	if len(filterTags) > 0 && !MatchesTags(ToStringSlice(rawTags), filterTags, TagModeAny) {
		return false, true
	}
	if len(filterLabels) > 0 && !MatchesLabels(ToStringMap(rawLabels), filterLabels) {
		return false, true
	}
	return true, true
}

// MatchComponent resolves simple selector templates against
// the merged component configuration before applying the normal scope gate.
// Templates that cannot be resolved stay undecidable so the caller preserves
// the full evaluation path rather than incorrectly excluding a component.
func (s Selector) MatchComponent(metadata, data map[string]any, leftDelim, rightDelim string) (inScope bool, decidable bool) {
	defer perf.Track(nil, "tags.Selector.MatchComponent")()

	selectors := make(map[string]any, 2)
	if len(s.Tags) > 0 {
		rawTags := metadata["tags"]
		if SelectorUnresolved(rawTags, leftDelim) {
			resolvedTags, ok := ResolveSelectorValue(rawTags, data, leftDelim, rightDelim)
			if !ok {
				return true, false
			}
			rawTags = resolvedTags
		}
		selectors["tags"] = rawTags
	}

	if len(s.Labels) > 0 {
		rawLabels, ok := resolveLabelSelector(metadata, data, s.Labels, leftDelim, rightDelim)
		if !ok {
			return true, false
		}
		selectors["labels"] = rawLabels
	}

	return matchesMetadata(selectors, s.Tags, s.Labels, leftDelim)
}

// resolveLabelSelector narrows metadata.labels to only the requested filter
// keys and resolves any simple selector template against data, mirroring the
// metadata.tags resolution in MatchComponent. Returns
// ok=false when the selector must remain undecidable (narrowing is unsafe, or
// a resolved template value could not be determined), signaling the caller to
// preserve the full evaluation path rather than incorrectly excluding the
// component.
func resolveLabelSelector(metadata, data map[string]any, filterLabels map[string]string, leftDelim, rightDelim string) (rawLabels any, ok bool) {
	// Narrow BEFORE the unresolved check only when narrowing is safe:
	// a non-map labels value (templated scalar) or a templated map key
	// makes the selector undecidable — narrowing first would collapse the
	// unresolved marker into a decidable non-match and wrongly exclude
	// the component.
	narrowed, safe := RequestedLabels(metadata["labels"], filterLabels, leftDelim)
	if !safe {
		return nil, false
	}
	rawLabels = any(narrowed)
	if SelectorUnresolved(rawLabels, leftDelim) {
		resolvedLabels, resolveOK := ResolveSelectorValue(rawLabels, data, leftDelim, rightDelim)
		if !resolveOK {
			return nil, false
		}
		rawLabels = resolvedLabels
	}
	return rawLabels, true
}
