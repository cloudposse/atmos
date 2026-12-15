package workflow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// The canonical name of the executable search path variable.
	envPathKey = "PATH"
	// The separator between the key and the value of a KEY=VALUE environment entry.
	envKeyValueSep = "="
)

// CustomCommandBaseEnv returns the environment a custom command step's execution environment
// starts from: the process environment with the global atmos.yaml `env` applied over it, plus the
// running binary. Execution and freshness both start from it, so their precedence cannot drift.
func CustomCommandBaseEnv(atmosConfig *schema.AtmosConfiguration) []string {
	defer perf.Track(atmosConfig, "workflow.CustomCommandBaseEnv")()

	// Start with current environment + global env from atmos.yaml to inherit PATH and other variables.
	// Each key is kept once, the global value winning, so a later command or step value that
	// replaces the key replaces the only entry and the shell cannot pick up a stale duplicate.
	env := uniqueEnvEntries(envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env))

	// Expose the absolute path of the running atmos binary so custom command steps can
	// re-invoke the SAME binary (e.g. `"${ATMOS_CLI_PATH:-atmos}" describe ...`) instead of
	// relying on a possibly-stale or absent `atmos` on PATH.
	if execPath, execErr := os.Executable(); execErr == nil {
		env = envpkg.UpdateEnvVar(env, "ATMOS_CLI_PATH", execPath)
		// Also prepend the running binary's directory to PATH so custom command steps can
		// invoke a bare `atmos` and resolve to the SAME binary — even when atmos isn't on
		// the caller's PATH (e.g. `./build/atmos <cmd>`). Keeps example steps readable.
		env = envpkg.EnsureBinaryInPath(env, execPath)
	}
	return env
}

// CustomCommandStepEnv returns a custom command step's `env:` map with the configured case mapping
// applied, the map both its execution environment and its freshness environment are built from.
func CustomCommandStepEnv(atmosConfig *schema.AtmosConfiguration, step *schema.Task) map[string]string {
	defer perf.Track(atmosConfig, "workflow.CustomCommandStepEnv")()

	if atmosConfig.CaseMaps == nil {
		return step.Env
	}
	return atmosConfig.CaseMaps.ApplyCase("env", step.Env)
}

// uniqueEnvEntries keeps one KEY=VALUE entry per key: the last value, at the position of the
// key's first entry. Keys compare exactly, as envpkg.UpdateEnvVar compares them.
func uniqueEnvEntries(env []string) []string {
	out := make([]string, 0, len(env))
	index := make(map[string]int, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, envKeyValueSep)
		if i, ok := index[key]; ok {
			out[i] = entry
			continue
		}
		index[key] = len(out)
		out = append(out, entry)
	}
	return out
}

// envSliceToTemplateMap converts KEY=VALUE entries to a map, a later entry winning over an earlier
// one with the same key, the way execution writes them into the step template environment.
func envSliceToTemplateMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, envKeyValueSep); ok {
			out[key] = value
		}
	}
	return out
}

// CommandFreshnessParams groups the inputs of a custom command step's freshness environment.
type CommandFreshnessParams struct {
	Command *schema.Command
	Step    *schema.Task
	// StepName names the step in render errors.
	StepName string
	// StepEnv is the step's `env:` map after the configured case mapping (CustomCommandStepEnv),
	// the map the step's execution environment is built from.
	StepEnv map[string]string
	// AtmosConfig supplies the global atmos.yaml `env` of the base environment (see
	// CustomCommandBaseEnv).
	AtmosConfig *schema.AtmosConfiguration
	Declared    freshness.StepDeclarations
	// ComponentEnv reports that execution exports a custom component's `env` section between the
	// base environment and the command env. That section loads with the component configuration,
	// after freshness is checked.
	ComponentEnv bool
	// IdentityEnv reports that execution adds an identity's credentials between the command env
	// and the step env. They are prepared after freshness is checked.
	IdentityEnv bool
}

// commandFreshnessEnv returns the environment a custom command step's inputs.sources and
// artifacts.paths render with as {{ .env.* }}. Its layers and precedence match the step's
// execution environment: the base environment (process env, then the global atmos.yaml `env`),
// then the custom component's `env` section when the command has one, then the command-level
// `env:` list in order (each value rendering with the values before it), then the running
// binary's directory on PATH, then the identity's credentials when the command uses one, then the
// step's own `env:` map (each value rendering with everything before it). The component env and
// identity credentials load only when the step runs, so a key they may set and a later layer does
// not replace is unresolved. A !literal value is used exactly as written. A value produced by
// valueCommand, one that fails to render because it needs data loaded later (such as component
// configuration), and one whose template reads an unresolved key are unresolved (see
// Variables.FreshnessEnv); freshness fails only when a pattern's template reads one, even in a
// branch condition.
func commandFreshnessEnv(stepVars *stepPkg.Variables, params *CommandFreshnessParams) stepPkg.FreshnessEnvResult {
	if len(freshness.TemplatedPatterns(params.Declared, stepVars.TemplateDelimiters())) == 0 {
		// Every pattern is literal, so the patterns read no env value.
		return stepPkg.FreshnessEnvResult{}
	}
	commandLayer := stepPkg.FreshnessEnvLayer{
		Name:       fmt.Sprintf("command %q env", params.Command.Name),
		Sequential: true,
	}
	for _, v := range params.Command.Env {
		commandLayer.Values = append(commandLayer.Values, stepPkg.FreshnessEnvValue{
			Key:      strings.TrimSpace(v.Key),
			Value:    v.Value,
			Literal:  slices.Contains(v.LiteralFields, commandEnvValueField),
			Deferred: v.ValueCommand != "",
		})
	}

	literalStep := &schema.WorkflowStep{LiteralFields: params.Step.LiteralFields}
	keys := make([]string, 0, len(params.StepEnv))
	for key := range params.StepEnv {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	stepLayer := stepPkg.FreshnessEnvLayer{Name: fmt.Sprintf("step %q env", params.StepName)}
	for _, key := range keys {
		stepLayer.Values = append(stepLayer.Values, stepPkg.FreshnessEnvValue{
			Key:     key,
			Value:   params.StepEnv[key],
			Literal: literalStep.IsLiteralEnv(key),
		})
	}

	// Execution re-adds the running binary's directory to PATH after the command env, since a
	// command env can replace PATH; step env values render with the adjusted PATH. Execution
	// adjusts the first PATH entry of its ordered environment, whatever its case (Windows uses
	// "Path"), so the template environment adjusts the same key.
	base := CustomCommandBaseEnv(params.AtmosConfig)
	pathKey := firstPathKey(base, params.Command.Env)
	commandLayer.Adjust = func(env map[string]string) { ensureBinaryInTemplatePath(env, pathKey) }
	layers := make([]stepPkg.FreshnessEnvLayer, 0, 4)
	if params.ComponentEnv {
		layers = append(layers, stepPkg.FreshnessEnvLayer{Name: "component env", Opaque: true})
	}
	layers = append(layers, commandLayer)
	if params.IdentityEnv {
		layers = append(layers, stepPkg.FreshnessEnvLayer{Name: "identity credentials env", Opaque: true})
	}
	layers = append(layers, stepLayer)

	return stepVars.FreshnessEnv(&stepPkg.FreshnessEnvRequest{
		Base:     envSliceToTemplateMap(base),
		Layers:   layers,
		Declared: params.Declared,
	})
}

// firstPathKey returns the key of the PATH entry that execution's ordered environment holds first
// after the command env is applied: the first PATH key of any case in base, then, when base has
// none, the first one the command env adds (a command env key replaces an exact-case entry in
// place and appends any other). It returns "" when neither sets PATH.
func firstPathKey(base []string, commandEnv []schema.CommandEnv) string {
	for _, entry := range base {
		if key, _, ok := strings.Cut(entry, envKeyValueSep); ok && strings.EqualFold(key, envPathKey) {
			return key
		}
	}
	for _, v := range commandEnv {
		if key := strings.TrimSpace(v.Key); strings.EqualFold(key, envPathKey) {
			return key
		}
	}
	return ""
}

// ensureBinaryInTemplatePath puts the running binary's directory on the PATH of env, as execution
// does after applying the command env: it adjusts pathKey, the PATH entry execution adjusts (see
// firstPathKey), and adds PATH when there is none.
func ensureBinaryInTemplatePath(env map[string]string, pathKey string) {
	execPath, err := os.Executable()
	if err != nil {
		return
	}
	if pathKey == "" {
		pathKey = envPathKey
	}
	value, ok := env[pathKey]
	if !ok {
		// Execution has no entry under this key either, so it appends PATH.
		env[envPathKey] = filepath.Dir(execPath)
		return
	}
	entry := envpkg.EnsureBinaryInPath([]string{pathKey + envKeyValueSep + value}, execPath)
	env[pathKey] = strings.TrimPrefix(entry[0], pathKey+envKeyValueSep)
}

// SyncTemplatePath copies every PATH entry of the ordered execution environment env, whatever its
// case, into stepVars, so the step templates read the PATH values the step's process receives.
func SyncTemplatePath(stepVars *stepPkg.Variables, env []string) {
	defer perf.Track(nil, "workflow.SyncTemplatePath")()

	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, envKeyValueSep); ok && strings.EqualFold(key, envPathKey) {
			stepVars.SetEnv(key, value)
		}
	}
}

// RenderCommandStepFreshness renders a custom command step's inputs.sources and artifacts.paths
// with the step's template data and its freshness environment (see commandFreshnessEnv). A
// pattern that reads an unresolved env value fails with ErrFreshnessEnvResolve naming the key.
func RenderCommandStepFreshness(stepVars *stepPkg.Variables, params *CommandFreshnessParams) (freshness.StepDeclarations, error) {
	defer perf.Track(nil, "workflow.RenderCommandStepFreshness")()

	if len(freshness.TemplatedPatterns(params.Declared, stepVars.TemplateDelimiters())) == 0 {
		return params.Declared, nil
	}
	env := commandFreshnessEnv(stepVars, params)
	return stepVars.FreshnessEnvRenderer(params.StepName, env).Apply(params.Declared)
}

// CommandStepRenderVars returns the variables a custom command step's fields (command, output,
// stack) render with: stepVars with the step's resolved env applied, so a field reads the same
// {{ .env.* }} values as the step's process and its freshness patterns. The env is applied to a
// copy, so a step-only key does not leak into later steps' templates; stepVars is returned
// unchanged when the step has no env.
func CommandStepRenderVars(stepVars *stepPkg.Variables, stepEnv map[string]string) *stepPkg.Variables {
	defer perf.Track(nil, "workflow.CommandStepRenderVars")()

	if len(stepEnv) == 0 {
		return stepVars
	}
	renderVars := stepVars.Clone()
	for key, value := range stepEnv {
		renderVars.SetEnv(key, value)
	}
	return renderVars
}

// CommandImageFreshnessParams holds what a custom command step's `artifacts.images` registry
// lookup needs.
type CommandImageFreshnessParams struct {
	AtmosConfig *schema.AtmosConfiguration
	Command     *schema.Command
	Step        *schema.Task
	StepName    string
	StepVars    *stepPkg.Variables
	AuthManager types.AuthManager
	Identity    string
	When        schema.Condition
	// TemplateData builds the invocation roots every step's templates see.
	TemplateData func() map[string]any
	// LoadComponent resolves the custom component the command declares and returns its
	// configuration and the KEY=VALUE entries of its `env` section. Nil means the command has no
	// custom component.
	LoadComponent func() (config map[string]any, env []string, err error)
	// Artifacts are the step's freshness artifacts, with paths already rendered.
	Artifacts *schema.Artifacts
}

// CommandImageFreshness is the outcome of a custom command step's `artifacts.images` preparation.
type CommandImageFreshness struct {
	// Artifacts holds the step's freshness artifacts with the image references rendered.
	Artifacts *schema.Artifacts
	// Env is the registry environment the step runs with.
	Env map[string]string
	// TemplateData holds the component data loaded for the lookup, or nil when none was loaded.
	TemplateData map[string]any
}

// PrepareCommandImageFreshness renders a custom command step's `artifacts.images` and resolves the
// registry environment the step runs with (command env, identity, step env), with that environment
// exposed as `.env`. The component data and its env load before the lookup; the returned template
// data holds them so the step reuses them, and is nil when they were not loaded.
func PrepareCommandImageFreshness(p *CommandImageFreshnessParams) (CommandImageFreshness, error) {
	defer perf.Track(p.AtmosConfig, "workflow.PrepareCommandImageFreshness")()

	p.StepVars.SetTemplateData(p.TemplateData())
	var preparedData map[string]any
	freshnessEnv := &CommandStepEnv{
		BaseEnv:           envpkg.MergeGlobalEnv(os.Environ(), p.AtmosConfig.Env),
		CommandEnv:        p.Command.Env,
		StepEnv:           CustomCommandStepEnv(p.AtmosConfig, p.Step),
		StepLiteralFields: p.Step.LiteralFields,
		Resolve:           p.StepVars.ResolveWith,
	}
	opts := &StepFreshnessOptions{
		AuthManager: p.AuthManager,
		StepName:    p.StepName,
		Identity:    p.Identity,
		Resolve:     p.StepVars.Resolve,
		ResolveWith: p.StepVars.ResolveWith,
		Env:         freshnessEnv,
		When:        p.When,
	}
	if p.LoadComponent != nil {
		opts.LoadTemplateData = func() error {
			componentConfig, componentEnv, err := p.LoadComponent()
			if err != nil {
				return err
			}
			preparedData = p.TemplateData()
			preparedData["Component"] = componentConfig
			p.StepVars.SetTemplateData(preparedData)
			freshnessEnv.ComponentEnv = componentEnv
			return nil
		}
	}
	artifacts, env, err := PrepareStepFreshness(context.Background(), p.Artifacts, opts)
	return CommandImageFreshness{Artifacts: artifacts, Env: env, TemplateData: preparedData}, err
}

// ResolveStepStack returns a workflow step's effective stack. The workflow `stack` attribute
// overrides the stack in the `command` (if specified), the step `stack` attribute overrides the
// workflow `stack` attribute, and the stack defined on the command line has the highest priority.
func ResolveStepStack(workflowDefinition *schema.WorkflowDefinition, step *schema.WorkflowStep, commandLineStack string) string {
	defer perf.Track(nil, "workflow.ResolveStepStack")()

	finalStack := ""
	if workflowStack := strings.TrimSpace(workflowDefinition.Stack); workflowStack != "" {
		finalStack = workflowStack
	}
	if stepStack := strings.TrimSpace(step.Stack); stepStack != "" {
		finalStack = stepStack
	}
	if commandLineStack != "" {
		finalStack = commandLineStack
	}
	return finalStack
}

// PrepareStepEnvFunc assembles a workflow step's execution environment from the base environment
// and its resolved workflow, persistent env-step, and step env layers, then applies the identity's
// credentials when identity is set. Workflow execution supplies its own implementation, so the
// freshness environment matches the one the step runs with.
type PrepareStepEnvFunc func(identity string, workflowEnv, persistentEnv, stepEnv map[string]string) ([]string, error)

// WorkflowFreshnessEnv groups the environment layers and the effective stack a workflow step's
// command renders with.
type WorkflowFreshnessEnv struct {
	WorkflowEnv   map[string]string
	PersistentEnv map[string]string
	BaseEnv       []string
	// Stack is the step's effective stack (see ResolveStepStack), exposed as {{ .flags.stack }}.
	Stack string
	// Identity is the identity the step runs with (step `identity:`, then the command line). Empty
	// for a step that runs without one.
	Identity string
	// PrepareEnv assembles the step environment and applies the identity.
	PrepareEnv PrepareStepEnvFunc
}

// RenderWorkflowFreshness renders the inputs.sources and artifacts.paths of a workflow step with
// the variables its command renders with: prior step results, flags with the step's own effective
// stack as {{ .flags.stack }}, and the step environment (base, workflow, env-step, and step `env:`
// layers) as {{ .env.* }}. The env layers render with the same stack, as they do when the step
// runs. When the step runs with an identity and a pattern reads {{ .env.* }}, the identity's
// environment is applied too, since it can replace keys such as AWS_PROFILE; a step without an
// identity, or whose patterns read no env value, never authenticates here. An env layer that fails
// to render, or an identity environment that cannot be prepared, returns an error wrapping
// ErrFreshnessEnvResolve, so the step fails instead of computing freshness from a partial
// environment. Nil vars only checks that every pattern is literal.
func RenderWorkflowFreshness(vars *stepPkg.Variables, step *schema.WorkflowStep, env *WorkflowFreshnessEnv, declared freshness.StepDeclarations) (freshness.StepDeclarations, error) {
	defer perf.Track(nil, "workflow.RenderWorkflowFreshness")()

	if vars == nil {
		return freshness.PatternRenderer{StepName: step.Name}.Apply(declared)
	}
	// Render on a copy that carries the step's own stack, so a stale stack from an earlier step
	// never reaches this step's env values or patterns.
	vars = vars.Clone()
	vars.SetFlag("stack", env.Stack)
	identity := env.Identity
	if !patternsReadEnv(declared, vars) {
		identity = ""
	}
	stepEnv, err := workflowFreshnessEnv(step, env, identity, vars)
	if err != nil {
		return freshness.StepDeclarations{}, err
	}
	return vars.FreshnessPatternRenderer(step.Name, envpkg.SliceToMap(stepEnv)).Apply(declared)
}

// RenderWorkflowStepFreshness renders a workflow step's freshness declarations (see
// RenderWorkflowFreshness) and sorts a failure by its effect: an environment that fails to resolve
// is a step error (the step fails and the workflow continues with failure status), and any other
// render failure is fatal to the workflow.
func RenderWorkflowStepFreshness(vars *stepPkg.Variables, step *schema.WorkflowStep, env *WorkflowFreshnessEnv, declared freshness.StepDeclarations) (rendered freshness.StepDeclarations, stepErr, fatalErr error) {
	defer perf.Track(nil, "workflow.RenderWorkflowStepFreshness")()

	rendered, err := RenderWorkflowFreshness(vars, step, env, declared)
	switch {
	case err == nil:
		return rendered, nil, nil
	case errors.Is(err, errUtils.ErrFreshnessEnvResolve):
		return freshness.StepDeclarations{}, err, nil
	default:
		return freshness.StepDeclarations{}, nil, err
	}
}

// patternsReadEnv reports whether any templated inputs.sources or artifacts.paths pattern may read
// an {{ .env.* }} value on any render pass, so a pattern whose first pass writes an env read for
// a later pass (for example `{{ "{{ .env.AWS_PROFILE }}" }}`) counts too. A pass that fails to
// parse reports no read; rendering reports the error.
func patternsReadEnv(declared freshness.StepDeclarations, vars *stepPkg.Variables) bool {
	delims := vars.TemplateDelimiters()
	readsEnv := func(name, text string) bool {
		keys, dynamic, err := freshness.EnvReads(name, text, delims)
		return err == nil && (dynamic || len(keys) > 0)
	}
	for _, pattern := range freshness.TemplatedPatterns(declared, delims) {
		if vars.AnyTemplatePass(pattern, readsEnv) {
			return true
		}
	}
	return false
}

// workflowFreshnessEnv assembles the environment a workflow step's command renders with, resolving
// the workflow and step env layers with vars against the base environment, as execution does. A
// layer that fails to resolve, or an identity environment that cannot be prepared, is returned as
// an error wrapping ErrFreshnessEnvResolve.
func workflowFreshnessEnv(step *schema.WorkflowStep, env *WorkflowFreshnessEnv, identity string, vars *stepPkg.Variables) ([]string, error) {
	overlay := envpkg.SliceToMap(env.BaseEnv)
	renderStepEnv, literalStepEnv := step.SplitLiteralEnv(step.Env)
	workflowEnv, workflowErr := resolveEnvValues(env.WorkflowEnv, overlay, vars.ResolveWithFallback, nil)
	stepEnv, stepErr := resolveEnvValues(renderStepEnv, overlay, vars.ResolveWithFallback, nil)
	if err := errors.Join(workflowErr, stepErr); err != nil {
		return nil, fmt.Errorf("%w: step %q: %w", errUtils.ErrFreshnessEnvResolve, step.Name, err)
	}
	maps.Copy(stepEnv, literalStepEnv)
	prepared, err := env.PrepareEnv(identity, workflowEnv, env.PersistentEnv, stepEnv)
	if err != nil {
		return nil, fmt.Errorf("%w: step %q: %w", errUtils.ErrFreshnessEnvResolve, step.Name, err)
	}
	return prepared, nil
}

// ComputeStepFacts renders the step's `artifacts.images` into declared, resolves the registry
// environment the step runs with (opts), and computes the step's freshness facts against id.
func ComputeStepFacts(checker *freshness.Checker, declared *freshness.StepDeclarations, id freshness.StepIdentity, opts *StepFreshnessOptions) (freshness.Facts, error) {
	defer perf.Track(nil, "workflow.ComputeStepFacts")()

	artifacts, env, err := PrepareStepFreshness(context.Background(), declared.Artifacts, opts)
	if err != nil {
		return freshness.Facts{}, err
	}
	declared.Artifacts = artifacts
	id.Env = env
	return checker.Compute(opts.When, *declared, id)
}

// StepRecordParams holds what a step's freshness success record needs.
type StepRecordParams struct {
	Checker *freshness.Checker
	// Vars are the variables the step's own fields render with, holding the environment the step
	// runs with (see CommandStepRenderVars).
	Vars *stepPkg.Variables
	// Env is merged over the template environment of Vars for these renders only. Nil when Vars
	// already holds the step's environment.
	Env map[string]string
	// Declared are the step's freshness declarations as written, before any rendering.
	Declared freshness.StepDeclarations
	ID       freshness.StepIdentity
	// Step, when set, is the step whose `timeout:` bounds the artifact lock wait together with the
	// step's work (see StepRecord.Context). StepType is the step's effective type, and TimeoutVars
	// render a templated timeout.
	Step        *schema.WorkflowStep
	StepType    string
	TimeoutVars *stepPkg.Variables
}

// StepRecord records a step's freshness state for the run that is about to start. The step's
// inputs.sources and artifacts.paths are rendered with the environment the step runs with, so the
// record describes the files this run writes even when a value such as a time-based template
// renders differently than it did for the freshness check. The artifact paths stay locked (see
// freshness.LockArtifacts) until Finish, so another Atmos run cannot write them between the step's
// command and the hash of its output. When the step's `timeout:` bounds its whole run, one deadline
// starts before the lock wait and also bounds the work run under Context.
type StepRecord struct {
	checker  *freshness.Checker
	declared freshness.StepDeclarations
	id       freshness.StepIdentity
	lock     *freshness.ArtifactLock
	skip     bool
	deadline *stepPkg.StepDeadline
}

// BeginStepRecord renders the step's declarations for its record and locks its artifact paths,
// waiting while another run holds them. A declaration that fails to render here leaves the step
// without a record, so it runs again next time; a lock that cannot be taken is returned as an error.
// When p.Step sets a `timeout:` that bounds the whole step, the deadline starts here, so a lock
// wait counts against it.
func BeginStepRecord(ctx context.Context, p *StepRecordParams) (*StepRecord, error) {
	defer perf.Track(nil, "workflow.BeginStepRecord")()

	record := &StepRecord{checker: p.Checker, declared: p.Declared, id: p.ID}
	if p.Step != nil && stepPkg.StepTimeoutBoundsRetries(p.StepType) {
		deadline, err := stepPkg.StartStepDeadline(ctx, p.Step, p.TimeoutVars)
		if err != nil {
			return nil, err
		}
		record.deadline = deadline
		ctx = deadline.Context()
	}
	if p.Vars != nil && len(freshness.TemplatedPatterns(p.Declared, p.Vars.TemplateDelimiters())) > 0 {
		rendered, err := p.Vars.FreshnessPatternRenderer(p.ID.StepName, p.Env).Apply(p.Declared)
		if err != nil {
			log.Debug("Step freshness is not recorded, its patterns did not render with the step environment", "step", p.ID.StepName, "error", err)
			record.skip = true
			return record, nil
		}
		record.declared = rendered
	}
	lock, err := freshness.LockArtifacts(ctx, record.declared, p.ID)
	if err != nil {
		err = record.deadline.Wrap(err)
		record.deadline.Stop()
		return nil, err
	}
	record.lock = lock
	return record, nil
}

// BeginStepDeadline starts the `timeout:` of a step that records no freshness state, so a wait the
// caller runs before the step's work, such as the readiness gate for background services, counts
// against the same deadline as the work, its retries and backoff. It returns nil when the step type
// gives `timeout:` another meaning or the step sets none. The record holds no lock and saves nothing.
func BeginStepDeadline(ctx context.Context, step *schema.WorkflowStep, stepType string, vars *stepPkg.Variables) (*StepRecord, error) {
	defer perf.Track(nil, "workflow.BeginStepDeadline")()

	if step == nil || strings.TrimSpace(step.Timeout) == "" || !stepPkg.StepTimeoutBoundsRetries(stepType) {
		return nil, nil
	}
	deadline, err := stepPkg.StartStepDeadline(ctx, step, vars)
	if err != nil {
		return nil, err
	}
	return &StepRecord{skip: true, deadline: deadline}, nil
}

// Context returns the context the step's work runs under: the deadline BeginStepRecord started,
// or parent when it started none.
func (r *StepRecord) Context(parent context.Context) context.Context {
	defer perf.Track(nil, "workflow.StepRecord.Context")()

	if r == nil || r.deadline == nil {
		return parent
	}
	return r.deadline.Context()
}

// Bound returns a context that ends when the deadline BeginStepRecord started ends or when parent
// is canceled, and a function that releases it. Unlike Context, it keeps parent's cancellation, so
// a wait the caller runs before the step's work, such as the readiness gate for background
// services, ends at the step's `timeout:` and still stops on interrupt. With no deadline it returns
// parent.
func (r *StepRecord) Bound(parent context.Context) (context.Context, context.CancelFunc) {
	defer perf.Track(nil, "workflow.StepRecord.Bound")()

	if r == nil || r.deadline == nil {
		return parent, func() {}
	}
	if _, ok := r.deadline.Context().Deadline(); !ok {
		return parent, func() {}
	}
	// Derive from the deadline's own context, so an expiry here is the one Wrap reports as a step
	// timeout, and forward parent's cancellation into it.
	ctx, cancel := context.WithCancel(r.deadline.Context())
	stop := context.AfterFunc(parent, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// Wrap marks err as a step timeout when the deadline BeginStepRecord started ended the step. Any
// other error, including nil, is returned unchanged.
func (r *StepRecord) Wrap(err error) error {
	defer perf.Track(nil, "workflow.StepRecord.Wrap")()

	if r == nil {
		return err
	}
	return r.deadline.Wrap(err)
}

// WithEnv returns env with the entry from Env appended, so a process the step starts inherits the
// step's artifact locks. It returns env itself when the step holds no lock, and never changes the
// caller's slice.
func (r *StepRecord) WithEnv(env []string) []string {
	defer perf.Track(nil, "workflow.StepRecord.WithEnv")()

	entry := r.Env()
	if entry == "" {
		return env
	}
	return append(slices.Clip(env), entry)
}

// Env returns the KEY=VALUE entry that tells a nested Atmos run which artifact locks this step
// holds, or "" when it holds none.
func (r *StepRecord) Env() string {
	defer perf.Track(nil, "workflow.StepRecord.Env")()

	if r == nil {
		return ""
	}
	return r.lock.Env()
}

// Finish saves the record when the step succeeded and releases the artifact locks. A record that
// cannot be saved is returned as an error for the caller to log; it never fails the step.
func (r *StepRecord) Finish(succeeded bool) error {
	defer perf.Track(nil, "workflow.StepRecord.Finish")()

	if r == nil {
		return nil
	}
	defer r.Release()
	if !succeeded || r.skip {
		return nil
	}
	return r.checker.RecordStepSuccess(r.declared, r.id)
}

// Release releases the artifact locks and the step's deadline without saving a record. It is safe
// to call more than once.
func (r *StepRecord) Release() {
	defer perf.Track(nil, "workflow.StepRecord.Release")()

	if r == nil {
		return
	}
	r.lock.Release()
	r.deadline.Stop()
}
