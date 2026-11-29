package workflow

import (
	"errors"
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
	// TemplateEnv is the environment `{{ .env.NAME }}` resolves to in the step's own fields when the
	// step runs, laid over the template variables' own env: the entries a step's templates can see,
	// without credentials an identity adds. Nil means the layers do not describe it.
	TemplateEnv map[string]string
}

// StepEnvSource computes the environment layers of one step.
type StepEnvSource interface {
	// Layers returns the step's environment layers. The returned maps are never shared with the
	// source's inputs. The layers are best effort: when an entry fails to render, the error
	// reports it and the layers still hold every other entry, the base environment included, so a
	// caller can use them instead of dropping the whole environment.
	Layers() (StepEnvLayers, error)
}

// hasOverrides reports whether any layer changes the ambient environment.
func (l StepEnvLayers) hasOverrides() bool {
	if len(l.AfterIdentity) > 0 {
		return true
	}
	return slices.ContainsFunc(l.BeforeIdentity, func(m map[string]string) bool { return len(m) > 0 })
}

// changesEnvironment reports whether the layers describe an environment other than the process
// environment: a supplied base, or any layer on top of it.
func (l StepEnvLayers) changesEnvironment() bool {
	return l.Base != nil || l.hasOverrides()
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
	out := slices.Clone(base)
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

// Layers implements StepEnvSource. Workflow execution renders the workflow env and the step env
// against the base environment alone (neither sees the other, nor the persistent exports), and so
// does this method.
func (w *WorkflowStepEnv) Layers() (StepEnvLayers, error) {
	defer perf.Track(nil, "workflow.WorkflowStepEnv.Layers")()

	overlay := envpkg.SliceToMap(w.BaseEnv)
	workflowEnv, err := resolveEnvValues(w.WorkflowEnv, overlay, w.Resolve, nil)
	var stepEnv map[string]string
	if w.Step != nil {
		render, literal := w.Step.SplitLiteralEnv(w.Step.Env)
		var stepErr error
		stepEnv, stepErr = resolveEnvValues(render, overlay, w.Resolve, nil)
		err = errors.Join(err, stepErr)
		maps.Copy(stepEnv, literal)
	}
	layers := StepEnvLayers{
		Base:           w.BaseEnv,
		BeforeIdentity: []map[string]string{workflowEnv, maps.Clone(w.PersistentEnv), stepEnv},
	}
	// A workflow step's templated fields render with the step environment handed to the identity: the
	// base environment, then the workflow env, the persistent exports and the step env.
	layers.TemplateEnv = envpkg.SliceToMap(layers.beforeIdentity())
	return layers, err
}

// CommandStepEnv computes the environment of a custom command step the way command execution
// does: the command env over the base environment, then the identity, then the step env on top
// (so a step env value overrides identity credentials). Command env entries render in their
// declared order, each seeing the entries before it, and the step env renders against the base
// plus every command entry. Command env entries that run a `valueCommand` are not evaluated,
// because a lookup must not run user commands twice.
type CommandStepEnv struct {
	// BaseEnv is the process plus global environment the command starts from. Nil means the
	// process environment.
	BaseEnv []string
	// ComponentEnv holds KEY=VALUE entries of a custom component's `env` section. Execution exports
	// them over the base environment before the command env, without making them visible to
	// templates, and so do the layers.
	ComponentEnv []string
	// CommandEnv is the command-level env list.
	CommandEnv []schema.CommandEnv
	// StepEnv is the step's own env, with key case already restored.
	StepEnv map[string]string
	// StepLiteralFields marks the step env values written with !literal.
	StepLiteralFields []string
	// Resolve renders env values. Nil leaves values unrendered. The overlay it receives replaces
	// the template env, as execution does when it sets each entry on the step variables.
	Resolve ResolveEnvValueFunc
}

// Layers implements StepEnvSource.
func (c *CommandStepEnv) Layers() (StepEnvLayers, error) {
	defer perf.Track(nil, "workflow.CommandStepEnv.Layers")()

	base := c.BaseEnv
	if base == nil {
		base = os.Environ()
	}
	// The scope is private to this call: command entries join it as they resolve and the caller's
	// slices and maps are never written to.
	scope := make(map[string]string, len(base))
	maps.Copy(scope, envpkg.SliceToMap(base))
	commandEnv, err := c.resolveCommandEnv(scope)
	// Once the command env is applied, execution exports the component env under it and exposes the
	// whole environment to the step's own templates (its fields and its env).
	executionScope := c.executionScope(scope, commandEnv)
	stepEnv, stepErr := resolveEnvValues(c.StepEnv, executionScope, c.Resolve, func(key string) bool {
		return schema.IsLiteralEnvName(c.StepLiteralFields, key)
	})
	return StepEnvLayers{
		Base:           c.executionBase(base),
		BeforeIdentity: []map[string]string{commandEnv},
		AfterIdentity:  stepEnv,
		TemplateEnv:    executionScope,
	}, errors.Join(err, stepErr)
}

// executionScope returns the environment the step's own templates see when the step runs: the
// base environment, the component env over it, and the rendered command env over both. The
// result is a new map.
func (c *CommandStepEnv) executionScope(scope, commandEnv map[string]string) map[string]string {
	out := make(map[string]string, len(scope))
	maps.Copy(out, scope)
	for _, entry := range c.ComponentEnv {
		if key, value, ok := strings.Cut(entry, "="); ok {
			out[key] = value
		}
	}
	maps.Copy(out, commandEnv)
	return out
}

// executionBase returns base with the component env applied, the way execution exports it.
func (c *CommandStepEnv) executionBase(base []string) []string {
	if len(c.ComponentEnv) == 0 {
		return base
	}
	out := slices.Clone(base)
	for _, entry := range c.ComponentEnv {
		if key, value, ok := strings.Cut(entry, "="); ok {
			out = envpkg.UpdateEnvVar(out, key, value)
		}
	}
	return out
}

// resolveCommandEnv renders the command env entries in order. Each resolved entry is added to
// scope before the next one renders, as execution sets it on the step variables. An entry that
// fails to render is left out and reported, and the remaining entries still render.
func (c *CommandStepEnv) resolveCommandEnv(scope map[string]string) (map[string]string, error) {
	commandEnv := make(map[string]string, len(c.CommandEnv))
	var errs []error
	for _, entry := range c.CommandEnv {
		if entry.ValueCommand != "" {
			continue
		}
		value := entry.Value
		if !slices.Contains(entry.LiteralFields, commandEnvValueField) && c.Resolve != nil {
			rendered, err := c.Resolve(value, scope)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			value = rendered
		}
		key := strings.TrimSpace(entry.Key)
		commandEnv[key] = value
		scope[key] = value
	}
	return commandEnv, errors.Join(errs...)
}

// resolveEnvValues renders the values of envMap into a new map, never mutating envMap. Values
// for which literal returns true are copied as written. A value that fails to render is left out
// and reported in the returned error, and the other values still render.
func resolveEnvValues(envMap, overlay map[string]string, resolve ResolveEnvValueFunc, literal func(string) bool) (map[string]string, error) {
	out := make(map[string]string, len(envMap))
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(envMap)) {
		value := envMap[key]
		if resolve == nil || (literal != nil && literal(key)) {
			out[key] = value
			continue
		}
		rendered, err := resolve(value, overlay)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out[key] = rendered
	}
	return out, errors.Join(errs...)
}
