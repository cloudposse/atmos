package tags

import "github.com/cloudposse/atmos/pkg/perf"

// Selector matches any requested tag and all requested labels.
type Selector struct {
	Tags   []string
	Labels map[string]string
}

// MatchComponent evaluates requested tags and labels against the merged component.
// A definite mismatch excludes the component even if its other selector needs full evaluation.
func (s Selector) MatchComponent(metadata, data map[string]any, leftDelim, rightDelim string) (inScope bool, decidable bool) {
	defer perf.Track(nil, "tags.Selector.MatchComponent")()

	decidable = true
	if len(s.Tags) > 0 {
		raw := metadata["tags"]
		known := true
		if SelectorUnresolved(raw, leftDelim) {
			raw, known = ResolveSelectorValue(raw, data, leftDelim, rightDelim)
		}
		if known && !MatchesTags(ToStringSlice(raw), s.Tags, TagModeAny) {
			return false, true
		}
		decidable = known
	}
	if len(s.Labels) > 0 {
		raw, known := resolveLabelSelector(metadata, data, s.Labels, leftDelim, rightDelim)
		if known && !MatchesLabels(ToStringMap(raw), s.Labels) {
			return false, true
		}
		decidable = decidable && known
	}
	return true, decidable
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
