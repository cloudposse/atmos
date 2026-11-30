package freshness

import (
	"fmt"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

const (
	// FieldInputsSources names the inputs.sources field in render errors.
	FieldInputsSources = "inputs.sources"
	// FieldArtifactsPaths names the artifacts.paths field in render errors.
	FieldArtifactsPaths = "artifacts.paths"
)

// RenderFunc renders one freshness path pattern as a template, with the same template data and
// delimiters the step's other fields (for example `command`) render with.
type RenderFunc func(pattern string) (string, error)

// PatternRenderer renders the glob patterns of a step's inputs.sources and artifacts.paths before
// the Checker resolves them, so a templated path selects the file the step actually builds from
// instead of being globbed as literal text.
type PatternRenderer struct {
	// StepName names the step in render errors.
	StepName string
	// Delimiters is the template delimiter pair the step renders with. The zero value selects the
	// default pair.
	Delimiters delimiters.Delimiters
	// Render renders one pattern. Nil means the host already rendered the step (for example a
	// lifecycle hook renders its whole step payload), so patterns are only checked for template
	// text that is still present.
	Render RenderFunc
}

// Apply returns a copy of declared whose Inputs.Sources and Artifacts.Paths are rendered. A
// pattern without the opening delimiter is kept as written. A render failure, or a rendered
// pattern that still holds the opening delimiter, is an error naming the step, the field, and the
// pattern, so a template never silently becomes a literal glob that matches nothing. Declared is
// left unchanged; Preconditions is shared as is.
func (r PatternRenderer) Apply(declared StepDeclarations) (StepDeclarations, error) {
	defer perf.Track(nil, "freshness.PatternRenderer.Apply")()

	out := declared
	if declared.Inputs != nil {
		sources, err := r.renderPatterns(FieldInputsSources, declared.Inputs.Sources)
		if err != nil {
			return StepDeclarations{}, err
		}
		inputs := *declared.Inputs
		inputs.Sources = sources
		out.Inputs = &inputs
	}
	if declared.Artifacts != nil {
		paths, err := r.renderPatterns(FieldArtifactsPaths, declared.Artifacts.Paths)
		if err != nil {
			return StepDeclarations{}, err
		}
		artifacts := *declared.Artifacts
		artifacts.Paths = paths
		out.Artifacts = &artifacts
	}
	return out, nil
}

func (r PatternRenderer) renderPatterns(field string, patterns []string) ([]string, error) {
	if patterns == nil {
		return nil, nil
	}
	delims := r.Delimiters.Normalize()
	rendered := slices.Clone(patterns)
	for i, pattern := range patterns {
		if !delims.Contains(pattern) {
			continue
		}
		value := pattern
		if r.Render != nil {
			var err error
			if value, err = r.Render(pattern); err != nil {
				return nil, r.patternError(field, pattern, err).
					WithHintf("Fix the template in `%s`, or check that every value it references is set for this step.", field).
					Err()
			}
		}
		if delims.Contains(value) {
			return nil, r.patternError(field, pattern, nil).
				WithExplanationf("The pattern still contains the template opening `%s` after rendering, so it would be matched as literal text.", delims.Left).
				WithHintf("Check that the template in `%s` uses the configured step delimiters `%s` and `%s`.", field, delims.Left, delims.Right).
				Err()
		}
		rendered[i] = value
	}
	return rendered, nil
}

func (r PatternRenderer) patternError(field, pattern string, cause error) *errUtils.ErrorBuilder {
	where := fmt.Sprintf("step %q field %s pattern %q", r.StepName, field, pattern)
	builder := errUtils.Build(errUtils.ErrFreshnessPathTemplate).
		WithContext("step", r.StepName).
		WithContext("field", field).
		WithContext("pattern", pattern)
	if cause != nil {
		return builder.WithCause(fmt.Errorf("%s: %w", where, cause))
	}
	return builder.WithCausef("%s: the rendered pattern still contains template text", where)
}
