package step

import (
	"fmt"
	"maps"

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

	result := FreshnessEnvResult{Env: maps.Clone(req.Base), Unresolved: map[string]error{}}
	if result.Env == nil {
		result.Env = map[string]string{}
	}
	if len(freshness.TemplatedPatterns(req.Declared, v.TemplateDelimiters())) == 0 {
		return result
	}
	for i := range req.Layers {
		layer := &req.Layers[i]
		scope := result.Env
		if !layer.Sequential {
			scope = maps.Clone(result.Env)
		}
		for _, value := range layer.Values {
			v.applyFreshnessEnvValue(&result, scope, layer.Name, value)
		}
	}
	return result
}

// FreshnessEnvRenderer returns the renderer for a step's freshness patterns with env as the
// template environment. A rendered pattern that holds an unresolved placeholder fails with
// ErrFreshnessEnvResolve naming the key.
func (v *Variables) FreshnessEnvRenderer(stepName string, env FreshnessEnvResult) freshness.PatternRenderer {
	defer perf.Track(nil, "step.Variables.FreshnessEnvRenderer")()

	renderer := v.FreshnessPatternRenderer(stepName, env.Env)
	renderer.Unresolved = env.Unresolved
	return renderer
}

// applyFreshnessEnvValue writes one configured value into result.Env, rendering it with scope.
func (v *Variables) applyFreshnessEnvValue(result *FreshnessEnvResult, scope map[string]string, layerName string, value FreshnessEnvValue) {
	switch {
	case value.Deferred:
		result.markUnresolved(value.Key, fmt.Errorf("%s %q: %w", layerName, value.Key, errUtils.ErrFreshnessEnvDeferred))
	case value.Literal || !v.TemplateDelimiters().Contains(value.Value):
		result.Env[value.Key] = value.Value
	default:
		rendered, err := v.ResolveWith(value.Value, scope)
		if err != nil {
			result.markUnresolved(value.Key, fmt.Errorf("%s %q: %w", layerName, value.Key, err))
			return
		}
		result.Env[value.Key] = rendered
	}
}

// markUnresolved stores the unresolved placeholder for key and records why. The reason is kept
// even after a later layer replaces the key, since an earlier value may have carried the
// placeholder into another key.
func (r *FreshnessEnvResult) markUnresolved(key string, cause error) {
	r.Env[key] = freshness.UnresolvedEnvValue(key)
	r.Unresolved[key] = cause
}
