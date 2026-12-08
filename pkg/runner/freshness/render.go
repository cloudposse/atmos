package freshness

import (
	"fmt"
	"regexp"
	"slices"
	"sort"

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

var (
	// Field access: `.env.KEY` and `.Env.KEY`.
	envFieldRef = regexp.MustCompile(`\.(?:env|Env)\.([A-Za-z_][A-Za-z0-9_]*)`)
	// Index access: `index .env "KEY"` and `index .Env "KEY"`, with an optional `$` root.
	envIndexRef = regexp.MustCompile(`index\s+\$?\.(?:env|Env)\s+"([^"\\]+)"`)
	// Any reference to the env map, keyed or not.
	envAnyRef = regexp.MustCompile(`\.(?:env|Env)\b`)
)

// EnvReferences is the set of environment keys a group of templates reads.
type EnvReferences struct {
	// Keys lists the keys read through `.env.KEY`, `.Env.KEY`, or `index .env "KEY"`.
	Keys map[string]bool
	// Complete is false when a template reads the env map in another form (for example ranging
	// over it, or indexing it with a computed key), so Keys can miss a key the template reads.
	Complete bool
}

// Has reports whether key is one of the referenced keys.
func (r EnvReferences) Has(key string) bool {
	defer perf.Track(nil, "freshness.EnvReferences.Has")()

	return r.Keys[key]
}

// SortedKeys returns the referenced keys in sorted order.
func (r EnvReferences) SortedKeys() []string {
	defer perf.Track(nil, "freshness.EnvReferences.SortedKeys")()

	keys := make([]string, 0, len(r.Keys))
	for key := range r.Keys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Add records the env references of text into r.
func (r *EnvReferences) Add(text string) {
	defer perf.Track(nil, "freshness.EnvReferences.Add")()

	if r.Keys == nil {
		r.Keys = map[string]bool{}
	}
	matched := 0
	for _, m := range envFieldRef.FindAllStringSubmatch(text, -1) {
		r.Keys[m[1]] = true
		matched++
	}
	for _, m := range envIndexRef.FindAllStringSubmatch(text, -1) {
		r.Keys[m[1]] = true
		matched++
	}
	if len(envAnyRef.FindAllStringIndex(text, -1)) > matched {
		r.Complete = false
	}
}

// FindEnvReferences returns the environment keys that texts read. The detection is conservative:
// a reference it cannot attribute to one key marks the result incomplete.
func FindEnvReferences(texts ...string) EnvReferences {
	defer perf.Track(nil, "freshness.FindEnvReferences")()

	refs := EnvReferences{Keys: map[string]bool{}, Complete: true}
	for _, text := range texts {
		refs.Add(text)
	}
	return refs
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
