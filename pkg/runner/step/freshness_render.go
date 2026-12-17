package step

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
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

// FreshnessEnvValue is one configured env value that freshness patterns can read as {{ .env.KEY }}.
type FreshnessEnvValue struct {
	Key   string
	Value string
	// Literal keeps Value exactly as written (the value was written with the !literal tag).
	Literal bool
	// Deferred marks a value that only exists when the step runs (for example one produced by a
	// valueCommand). It is never computed here; the key holds an unresolved placeholder.
	Deferred bool
}

// FreshnessEnvLayer is one env layer, applied over the layers before it.
type FreshnessEnvLayer struct {
	// Name names the layer in render errors, for example `command "build" env`.
	Name   string
	Values []FreshnessEnvValue
	// Sequential makes each value render with the values before it in the same layer, as a
	// command-level env list renders. Otherwise each value renders with the earlier layers only,
	// as a step env map renders.
	Sequential bool
	// Opaque marks a layer whose keys and values are only known when the step runs, such as a
	// custom component's `env` section or an identity's credentials. After it, every key that a
	// later layer does not set is unresolved.
	Opaque bool
	// Adjust edits the environment after the layer's values are applied, the way execution does
	// between layers (for example putting the running binary's directory on PATH).
	Adjust func(env map[string]string)
}

// FreshnessEnvRequest describes the environment a step's freshness patterns render with.
type FreshnessEnvRequest struct {
	// Base is the starting environment, the same one the step's execution starts from (for
	// example the process environment with the global atmos.yaml env applied). Its values are
	// used as they are, as execution uses them.
	Base map[string]string
	// Layers are applied over Base in order, so a later layer wins on a key collision.
	Layers []FreshnessEnvLayer
	// Declared holds the patterns that render with the result.
	Declared freshness.StepDeclarations
}

// FreshnessEnvResult is the environment a step's freshness patterns render with.
type FreshnessEnvResult struct {
	// Env maps each key to its value. A key whose value could not be resolved before the step runs
	// holds freshness.UnresolvedEnvValue(key).
	Env map[string]string
	// Unresolved maps each key that received an unresolved placeholder to the reason.
	Unresolved map[string]error
	// opaque is the reason for the last Opaque layer; nil when there is none.
	opaque error
	// settled holds the keys set after the last Opaque layer.
	settled map[string]bool
}

// UnresolvedReads returns the keys among a template's env reads (see freshness.EnvReads) that
// cannot be resolved before the step runs: a key that holds an unresolved placeholder, or a key
// that an Opaque layer may set and no later layer replaces. A template that may read any key
// depends on every unresolved key. Each returned key has its reason in Unresolved.
func (r *FreshnessEnvResult) UnresolvedReads(keys []string, dynamic bool) []string {
	defer perf.Track(nil, "step.FreshnessEnvResult.UnresolvedReads")()

	if dynamic {
		keys = slices.Collect(maps.Keys(r.Env))
	}
	var out []string
	for _, key := range keys {
		if r.isUnresolved(key) && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	// A dynamic read may also reach a key that only an Opaque layer sets, which Env does not list.
	// That case is tracked apart from the keys in Env, so a real key spelled like opaqueAnyKey is
	// still checked for its placeholder above.
	if dynamic && r.opaque != nil && !slices.Contains(out, opaqueAnyKey) {
		if _, ok := r.Unresolved[opaqueAnyKey]; !ok {
			r.Unresolved[opaqueAnyKey] = fmt.Errorf("any key: %w", r.opaque)
		}
		out = append(out, opaqueAnyKey)
	}
	sort.Strings(out)
	return out
}

// opaqueAnyKey names "any key an Opaque layer may set" in UnresolvedReads results.
const opaqueAnyKey = "*"

// firstStepPassName is the name Variables.Resolve and ResolveWith give the template of their
// first render pass. Analyzing a pattern under the same name makes a `define` parse as it does
// when the pattern renders.
const firstStepPassName = "step-pass-1"

func (r *FreshnessEnvResult) isUnresolved(key string) bool {
	if len(freshness.UnresolvedEnvKeys(r.Env[key])) > 0 {
		return true
	}
	if r.opaque != nil && !r.settled[key] {
		if _, ok := r.Unresolved[key]; !ok {
			r.Unresolved[key] = fmt.Errorf("%q: %w", key, r.opaque)
		}
		return true
	}
	return false
}

// readsUnresolved reports the unresolved keys the template text reads when it renders as the
// template named name.
func (v *Variables) readsUnresolved(result *FreshnessEnvResult, name, text string) []string {
	keys, dynamic, err := freshness.EnvReads(name, text, v.TemplateDelimiters())
	if err != nil {
		// Rendering fails on the same parse error, which the caller reports.
		return nil
	}
	return result.UnresolvedReads(keys, dynamic)
}

// FreshnessEnv returns the environment a step's inputs.sources and artifacts.paths render with as
// {{ .env.* }}. It applies Base and then each layer in order, exactly as the step's execution
// environment is built, so precedence and render scope match execution.
//
// A value that fails to render (for example one that needs component configuration, which loads
// later) or that only exists when the step runs receives an unresolved placeholder that names the
// key, and the reason is recorded in Unresolved. Later values render over the placeholder
// normally: a value that replaces the key drops it, and a value that reads the key carries it.
// FreshnessEnvRenderer fails only a rendered pattern that still holds a placeholder.
//
// When every pattern is literal, no layer is applied and Env is Base.
func (v *Variables) FreshnessEnv(req *FreshnessEnvRequest) FreshnessEnvResult {
	defer perf.Track(nil, "step.Variables.FreshnessEnv")()

	result := FreshnessEnvResult{Env: maps.Clone(req.Base), Unresolved: map[string]error{}, settled: map[string]bool{}}
	if result.Env == nil {
		result.Env = map[string]string{}
	}
	if len(freshness.TemplatedPatterns(req.Declared, v.TemplateDelimiters())) == 0 {
		return result
	}
	for i := range req.Layers {
		layer := &req.Layers[i]
		if layer.Opaque {
			result.opaque = fmt.Errorf("%s: %w", layer.Name, errUtils.ErrFreshnessEnvDeferred)
			result.settled = map[string]bool{}
		}
		scope := result.Env
		if !layer.Sequential {
			scope = maps.Clone(result.Env)
		}
		reads := &result
		if !layer.Sequential {
			// A non-sequential layer renders against the earlier layers only.
			snapshot := result
			snapshot.Env = scope
			snapshot.settled = maps.Clone(result.settled)
			reads = &snapshot
		}
		for _, value := range layer.Values {
			v.applyFreshnessEnvValue(&result, reads, scope, layer.Name, value)
		}
		if layer.Adjust != nil {
			layer.Adjust(result.Env)
		}
	}
	return result
}

// FreshnessEnvRenderer returns the renderer for a step's freshness patterns with env as the
// template environment. A rendered pattern that holds an unresolved placeholder fails with
// ErrFreshnessEnvResolve naming the key.
func (v *Variables) FreshnessEnvRenderer(stepName string, env FreshnessEnvResult) freshness.PatternRenderer {
	defer perf.Track(nil, "step.Variables.FreshnessEnvRenderer")()

	if env.Unresolved == nil {
		env.Unresolved = map[string]error{}
	}
	renderer := v.passChecked(&env).FreshnessPatternRenderer(stepName, env.Env)
	renderer.Unresolved = env.Unresolved
	renderer.UnresolvedReads = func(pattern string) []string {
		return v.readsUnresolved(&env, firstStepPassName, pattern)
	}
	return renderer
}

// applyFreshnessEnvValue writes one configured value into result.Env, rendering it with scope. A
// value whose template reads an unresolved key (see readsUnresolved, which sees reads that only
// steer a branch) becomes unresolved itself. The reads argument describes the environment that
// scope holds.
func (v *Variables) applyFreshnessEnvValue(result, reads *FreshnessEnvResult, scope map[string]string, layerName string, value FreshnessEnvValue) {
	// The key is settled once its value is written, after its own reads are checked, so a value
	// that reads its own key (PATH={{ .env.PATH }}:...) still sees the earlier state.
	defer func() { result.settled[value.Key] = true }()
	switch {
	case value.Deferred:
		result.markUnresolved(value.Key, fmt.Errorf("%s %q: %w", layerName, value.Key, errUtils.ErrFreshnessEnvDeferred))
	case value.Literal || !v.TemplateDelimiters().Contains(value.Value):
		result.Env[value.Key] = value.Value
	default:
		if keys := v.readsUnresolved(reads, firstStepPassName, value.Value); len(keys) > 0 {
			result.markUnresolved(value.Key, readsUnresolvedCause(reads, layerName, value.Key, keys))
			return
		}
		rendered, err := v.passChecked(reads).ResolveWith(value.Value, scope)
		var unresolved *freshness.UnresolvedReadsError
		switch {
		case errors.As(err, &unresolved):
			result.markUnresolved(value.Key, readsUnresolvedCause(reads, layerName, value.Key, unresolved.Keys))
		case err != nil:
			result.markUnresolved(value.Key, fmt.Errorf("%s %q: %w", layerName, value.Key, err))
		default:
			result.Env[value.Key] = rendered
		}
	}
}

// readsUnresolvedCause explains why a value that reads unresolved keys is unresolved itself.
func readsUnresolvedCause(reads *FreshnessEnvResult, layerName, key string, keys []string) error {
	causes := make([]error, 0, len(keys))
	for _, read := range keys {
		causes = append(causes, reads.Unresolved[read])
	}
	return fmt.Errorf("%s %q reads %s: %w", layerName, key, strings.Join(keys, ", "), errors.Join(causes...))
}

// passChecked returns a copy of v that checks the input of every template pass for unresolved env
// reads before rendering it. Rendering repeats while the output still holds template text, so a
// value that renders to a template reading REGION is only read by a later pass. Checking the
// original text alone would let that pass choose a branch from REGION's placeholder. The copy
// shares v's state and renders each pass the way v does.
func (v *Variables) passChecked(result *FreshnessEnvResult) *Variables {
	checked := *v
	checked.templateRenderer = func(name, input string, data any) (string, error) {
		if keys := v.readsUnresolved(result, name, input); len(keys) > 0 {
			return "", &freshness.UnresolvedReadsError{Keys: keys}
		}
		tree, _ := data.(map[string]any)
		return v.renderTemplatePass(name, input, tree)
	}
	return &checked
}

// markUnresolved stores the unresolved placeholder for key and records why. The reason is kept
// even after a later layer replaces the key, since an earlier value may have carried the
// placeholder into another key.
func (r *FreshnessEnvResult) markUnresolved(key string, cause error) {
	r.Env[key] = freshness.UnresolvedEnvValue(key)
	r.Unresolved[key] = cause
}

// AnyTemplatePass reports whether reads holds for the text of any render pass of input, checked
// before that pass renders. Passes run as Resolve runs them, with the current template data, and
// stop at the first pass reads accepts: every earlier pass read nothing reads reports, so its output
// does not depend on it. A pass that fails to render ends the check with false; rendering the
// input reports that error. The name passed to reads is the template name the pass renders with.
func (v *Variables) AnyTemplatePass(input string, reads func(name, text string) bool) bool {
	defer perf.Track(nil, "step.Variables.AnyTemplatePass")()

	passes := v.templatePasses
	if passes < 1 {
		passes = defaultTemplatePasses
	}
	delims := v.TemplateDelimiters()
	data := v.protectTemplateData(v.templateData())
	text := input
	for pass := 0; pass < passes; pass++ {
		if !delims.Contains(text) {
			return false
		}
		name := fmt.Sprintf("step-pass-%d", pass+1)
		if reads(name, text) {
			return true
		}
		processed, err := v.renderTemplatePass(name, text, data)
		if err != nil || processed == text || processed == "" {
			return false
		}
		text = processed
	}
	return false
}
