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

// FreshnessEnvValue is one configured env value that freshness patterns can read as {{ .env.KEY }}.
type FreshnessEnvValue struct {
	Key   string
	Value string
	// Literal keeps Value exactly as written (the value was written with the !literal tag).
	Literal bool
	// Deferred marks a value that only exists when the step runs (for example one produced by a
	// command). It is left out of the freshness environment.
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
	// Base is the starting environment (for example the process environment). Values holding
	// template text are left out, since they are configured values that a layer renders.
	Base map[string]string
	// Layers are applied over Base in order, so a later layer wins on a key collision.
	Layers []FreshnessEnvLayer
	// Declared holds the patterns that render with the result.
	Declared freshness.StepDeclarations
}

// FreshnessEnv returns the environment a step's inputs.sources and artifacts.paths render with as
// {{ .env.* }}, built with the same layer precedence the step's execution environment uses.
//
// Only the values the patterns need are rendered. When every pattern is literal, no env value is
// rendered. When the patterns reference env keys, those keys and the keys their values reference
// are rendered, and a value that fails to render returns an error wrapping ErrFreshnessEnvResolve
// that names the key. When a reference cannot be attributed to a key, every value is rendered, and
// a failure on a key the patterns do not reference leaves that key out instead of failing.
func (v *Variables) FreshnessEnv(req *FreshnessEnvRequest) (map[string]string, error) {
	defer perf.Track(nil, "step.Variables.FreshnessEnv")()

	env := v.UntemplatedValues(req.Base)
	patterns := freshness.TemplatedPatterns(req.Declared, v.TemplateDelimiters())
	if len(patterns) == 0 {
		return env, nil
	}
	refs := v.neededFreshnessEnvKeys(patterns, req.Layers)
	for i := range req.Layers {
		layer := &req.Layers[i]
		scope := env
		if !layer.Sequential {
			scope = maps.Clone(env)
		}
		for _, value := range layer.Values {
			if err := v.applyFreshnessEnvValue(env, scope, layer.Name, value, refs); err != nil {
				return nil, err
			}
		}
	}
	return env, nil
}

// applyFreshnessEnvValue writes one configured value into env, rendering it with scope when the
// patterns may read it. See FreshnessEnv for which values render and which failures are fatal.
func (v *Variables) applyFreshnessEnvValue(env, scope map[string]string, layerName string, value FreshnessEnvValue, refs freshness.EnvReferences) error {
	switch {
	case value.Deferred:
		return nil
	case value.Literal || !v.TemplateDelimiters().Contains(value.Value):
		env[value.Key] = value.Value
		return nil
	case !refs.Complete || refs.Has(value.Key):
		rendered, err := v.ResolveWith(value.Value, scope)
		if err == nil {
			env[value.Key] = rendered
			return nil
		}
		if refs.Has(value.Key) {
			return freshnessEnvError(layerName, value.Key, err)
		}
	}
	// The patterns never read this key (or it failed to render while unreferenced), so it is left
	// out instead of exposing raw template text.
	delete(env, value.Key)
	return nil
}

// neededFreshnessEnvKeys returns the env keys the patterns reference, extended with the keys the
// referenced values themselves reference, until no new key is added.
func (v *Variables) neededFreshnessEnvKeys(patterns []string, layers []FreshnessEnvLayer) freshness.EnvReferences {
	refs := freshness.FindEnvReferences(patterns...)
	delims := v.TemplateDelimiters()
	for {
		before := len(refs.Keys)
		for i := range layers {
			for _, value := range layers[i].Values {
				if refs.Has(value.Key) && !value.Literal && !value.Deferred && delims.Contains(value.Value) {
					refs.Add(value.Value)
				}
			}
		}
		if len(refs.Keys) == before {
			break
		}
	}
	return refs
}

func freshnessEnvError(layer, key string, cause error) error {
	return errUtils.Build(errUtils.ErrFreshnessEnvResolve).
		WithCause(fmt.Errorf("%s %q: %w", layer, key, cause)).
		WithContext("env", key).
		WithHintf("The inputs.sources or artifacts.paths templates read `%s`, so it renders before the step runs. Its value can use arguments, flags, earlier step results, and other env values, but not component configuration.", key).
		Err()
}
