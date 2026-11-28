package workflow

import (
	"maps"
	"os"
	"slices"
	"strings"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// commandEnvValueField names the custom command env field written with the !literal tag.
const commandEnvValueField = "value"

// ResolveEnvValueFunc renders one env value as a template. The overlay holds ambient variables
// that fill `{{ .env.NAME }}` when the step variables do not define them.
type ResolveEnvValueFunc func(value string, overlay map[string]string) (string, error)

// StepEnvLayers describes the environment a step executes with, in merge order, so a registry
// lookup can use the same environment. Later layers win.
type StepEnvLayers struct {
	// Base is the ambient environment. Nil means the process environment.
	Base []string
	// BeforeIdentity are the maps merged over Base before identity credentials are applied. The
	// identity sees them (workflow steps).
	BeforeIdentity []map[string]string
	// AfterIdentity is merged over the identity's environment, so it overrides identity
	// credentials (custom command step env).
	AfterIdentity map[string]string
}

// StepEnvSource computes the environment layers of one step.
type StepEnvSource interface {
	// Layers returns the step's environment layers. The returned maps are never shared with the
	// source's inputs.
	Layers() (StepEnvLayers, error)
}

// hasOverrides reports whether any layer changes the ambient environment.
func (l StepEnvLayers) hasOverrides() bool {
	if len(l.AfterIdentity) > 0 {
		return true
	}
	return slices.ContainsFunc(l.BeforeIdentity, func(m map[string]string) bool { return len(m) > 0 })
}

// base returns the ambient environment as a slice.
func (l StepEnvLayers) base() []string {
	if l.Base != nil {
		return l.Base
	}
	return os.Environ()
}

// beforeIdentity returns the ambient environment with the pre-identity layers applied, the way a
// workflow step builds the environment it hands to the identity.
func (l StepEnvLayers) beforeIdentity() []string {
	merged := make(map[string]string)
	for _, layer := range l.BeforeIdentity {
		maps.Copy(merged, layer)
	}
	base := l.base()
	out := make([]string, 0, len(base)+len(merged))
	out = append(out, base...)
	return append(out, envpkg.ConvertMapToSlice(merged)...)
}

// applyAfterIdentity merges the post-identity layer over env.
func (l StepEnvLayers) applyAfterIdentity(env map[string]string) map[string]string {
	if env == nil {
		env = make(map[string]string, len(l.AfterIdentity))
	}
	maps.Copy(env, l.AfterIdentity)
	return env
}

// WorkflowStepEnv computes the environment of a workflow step the way workflow execution does:
// the workflow env, then the persistent env-step exports, then the step env, merged over the base
// environment, and only then handed to the identity. Template values render against the base
// environment, and values written with !literal are kept as written.
type WorkflowStepEnv struct {
	// BaseEnv is the system, global, and toolchain environment the step starts from.
	BaseEnv []string
	// WorkflowEnv is the workflow-level env, before rendering.
	WorkflowEnv map[string]string
	// PersistentEnv holds the variables exported by earlier env steps.
	PersistentEnv map[string]string
	// Step supplies the step env and its !literal markers.
	Step *schema.WorkflowStep
	// Resolve renders env values. Nil leaves values unrendered.
	Resolve ResolveEnvValueFunc
}

// Layers implements StepEnvSource.
func (w *WorkflowStepEnv) Layers() (StepEnvLayers, error) {
	defer perf.Track(nil, "workflow.WorkflowStepEnv.Layers")()

	overlay := envpkg.SliceToMap(w.BaseEnv)
	workflowEnv, err := resolveEnvValues(w.WorkflowEnv, overlay, w.Resolve, nil)
	if err != nil {
		return StepEnvLayers{}, err
	}
	var stepEnv map[string]string
	if w.Step != nil {
		render, literal := w.Step.SplitLiteralEnv(w.Step.Env)
		stepEnv, err = resolveEnvValues(render, overlay, w.Resolve, nil)
		if err != nil {
			return StepEnvLayers{}, err
		}
		maps.Copy(stepEnv, literal)
	}
	return StepEnvLayers{
		Base:           w.BaseEnv,
		BeforeIdentity: []map[string]string{workflowEnv, maps.Clone(w.PersistentEnv), stepEnv},
	}, nil
}

// CommandStepEnv computes the environment of a custom command step the way command execution
// does: the command env over the base environment, then the identity, then the step env on top
// (so a step env value overrides identity credentials). Command env entries that run a
// `valueCommand` are not evaluated, because a lookup must not run user commands twice; and the
// custom component's `env` section is not included.
type CommandStepEnv struct {
	// BaseEnv is the process plus global environment the command starts from.
	BaseEnv []string
	// CommandEnv is the command-level env list.
	CommandEnv []schema.CommandEnv
	// StepEnv is the step's own env, with key case already restored.
	StepEnv map[string]string
	// StepLiteralFields marks the step env values written with !literal.
	StepLiteralFields []string
	// Resolve renders env values. Nil leaves values unrendered.
	Resolve ResolveEnvValueFunc
}

// Layers implements StepEnvSource.
func (c *CommandStepEnv) Layers() (StepEnvLayers, error) {
	defer perf.Track(nil, "workflow.CommandStepEnv.Layers")()

	overlay := envpkg.SliceToMap(c.BaseEnv)
	commandEnv := make(map[string]string, len(c.CommandEnv))
	for _, entry := range c.CommandEnv {
		if entry.ValueCommand != "" {
			continue
		}
		value := entry.Value
		if !slices.Contains(entry.LiteralFields, commandEnvValueField) && c.Resolve != nil {
			rendered, err := c.Resolve(value, overlay)
			if err != nil {
				return StepEnvLayers{}, err
			}
			value = rendered
		}
		commandEnv[strings.TrimSpace(entry.Key)] = value
	}
	stepEnv, err := resolveEnvValues(c.StepEnv, overlay, c.Resolve, func(key string) bool {
		return schema.IsLiteralEnvName(c.StepLiteralFields, key)
	})
	if err != nil {
		return StepEnvLayers{}, err
	}
	return StepEnvLayers{
		Base:           c.BaseEnv,
		BeforeIdentity: []map[string]string{commandEnv},
		AfterIdentity:  stepEnv,
	}, nil
}

// resolveEnvValues renders the values of envMap into a new map, never mutating envMap. Values
// for which literal returns true are copied as written.
func resolveEnvValues(envMap, overlay map[string]string, resolve ResolveEnvValueFunc, literal func(string) bool) (map[string]string, error) {
	out := make(map[string]string, len(envMap))
	for key, value := range envMap {
		if resolve == nil || (literal != nil && literal(key)) {
			out[key] = value
			continue
		}
		rendered, err := resolve(value, overlay)
		if err != nil {
			return nil, err
		}
		out[key] = rendered
	}
	return out, nil
}
