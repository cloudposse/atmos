package freshness

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

const (
	// FieldInputsSources names the inputs.sources field in render errors.
	FieldInputsSources = "inputs.sources"
	// FieldArtifactsPaths names the artifacts.paths field in render errors.
	FieldArtifactsPaths = "artifacts.paths"

	// The unresolvedEnvPrefix and unresolvedEnvSuffix constants enclose the key name of an unresolved env value.
	// The NUL bytes keep the placeholder distinct from real values: a process environment value
	// cannot hold a NUL byte, and file paths cannot either.
	unresolvedEnvPrefix = "\x00atmos-freshness-unresolved:"
	unresolvedEnvSuffix = "\x00"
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
	// Unresolved maps the key of each env value that the host could not resolve before the step
	// runs to the reason. The host stores UnresolvedEnvValue(key) as that key's value, so a
	// rendered pattern that holds the placeholder read the value, through any access form.
	Unresolved map[string]error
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
		if keys := UnresolvedEnvKeys(value); len(keys) > 0 {
			return nil, r.unresolvedEnvError(field, pattern, keys)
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

// unresolvedEnvError reports a pattern that read env values the host could not resolve before the
// step runs.
func (r PatternRenderer) unresolvedEnvError(field, pattern string, keys []string) error {
	causes := make([]error, 0, len(keys))
	for _, key := range keys {
		if cause := r.Unresolved[key]; cause != nil {
			causes = append(causes, cause)
		}
	}
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = fmt.Sprintf("%q", key)
	}
	where := fmt.Sprintf("step %q field %s pattern %q reads env %s", r.StepName, field, pattern, strings.Join(quoted, ", "))
	builder := errUtils.Build(errUtils.ErrFreshnessEnvResolve)
	if len(causes) > 0 {
		builder = builder.WithCausef("%s: %w", where, errors.Join(causes...))
	} else {
		builder = builder.WithCausef("%s", where)
	}
	return builder.
		WithContext("step", r.StepName).
		WithContext("field", field).
		WithContext("pattern", pattern).
		WithContext("env", strings.Join(keys, ", ")).
		WithHintf("The `%s` pattern reads `%s`, which depends on data that is not loaded until the step runs, such as component configuration or a valueCommand result. Build the path from arguments, flags, earlier step results, or env values that use only those.", field, strings.Join(keys, "`, `")).
		Err()
}

// UnresolvedEnvValue returns the placeholder a host stores as the value of env key when the value
// cannot be resolved before the step runs (for example it needs component configuration that is
// loaded later). Later env layers render over it normally: a value that replaces the key drops the
// placeholder, and a value that reads the key carries it forward. A PatternRenderer fails a
// rendered pattern that holds a placeholder, naming the key.
func UnresolvedEnvValue(key string) string {
	defer perf.Track(nil, "freshness.UnresolvedEnvValue")()

	return unresolvedEnvPrefix + key + unresolvedEnvSuffix
}

// UnresolvedEnvKeys returns the sorted, distinct keys of the UnresolvedEnvValue placeholders in
// text.
func UnresolvedEnvKeys(text string) []string {
	defer perf.Track(nil, "freshness.UnresolvedEnvKeys")()

	var keys []string
	for {
		start := strings.Index(text, unresolvedEnvPrefix)
		if start < 0 {
			break
		}
		text = text[start+len(unresolvedEnvPrefix):]
		end := strings.Index(text, unresolvedEnvSuffix)
		if end < 0 {
			break
		}
		if key := text[:end]; !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		text = text[end+len(unresolvedEnvSuffix):]
	}
	sort.Strings(keys)
	return keys
}

// TemplatedPatterns returns the inputs.sources and artifacts.paths patterns of declared that hold
// the opening delimiter of delims, the patterns a PatternRenderer renders. An empty result means
// every freshness pattern is literal, so rendering them needs no template data.
func TemplatedPatterns(declared StepDeclarations, delims delimiters.Delimiters) []string {
	defer perf.Track(nil, "freshness.TemplatedPatterns")()

	delims = delims.Normalize()
	sources, artifacts := sourceAndArtifactPatterns(declared.Inputs, declared.Artifacts)
	var out []string
	for _, pattern := range append(append([]string(nil), sources...), artifacts...) {
		if delims.Contains(pattern) {
			out = append(out, pattern)
		}
	}
	return out
}
