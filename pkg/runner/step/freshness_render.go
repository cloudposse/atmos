package step

import (
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
)

// FreshnessPatternRenderer returns the renderer for a step's inputs.sources and artifacts.paths
// patterns. It renders with these variables' template data, renderer, and delimiters, the same
// way ResolveWith renders the step's `command`, with envOverlay merged over the template
// environment for these renders only.
func (v *Variables) FreshnessPatternRenderer(stepName string, envOverlay map[string]string) freshness.PatternRenderer {
	defer perf.Track(nil, "step.Variables.FreshnessPatternRenderer")()

	return freshness.PatternRenderer{
		StepName:   stepName,
		Delimiters: v.TemplateDelimiters(),
		Render: func(pattern string) (string, error) {
			return v.ResolveWith(pattern, envOverlay)
		},
	}
}

// UntemplatedValues returns the entries of values that hold no template opening for these
// variables' delimiters. Hosts use it to expose configured env values to a render that runs
// before those values are themselves rendered, without exposing raw template text.
func (v *Variables) UntemplatedValues(values map[string]string) map[string]string {
	defer perf.Track(nil, "step.Variables.UntemplatedValues")()

	delims := v.TemplateDelimiters()
	out := make(map[string]string, len(values))
	for key, value := range values {
		if !delims.Contains(value) {
			out[key] = value
		}
	}
	return out
}
