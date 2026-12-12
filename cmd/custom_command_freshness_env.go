package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component/custom"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
)

// customCommandBaseEnv returns the environment a custom command step's execution environment
// starts from: the process environment with the global atmos.yaml `env` applied over it, plus the
// running binary. Execution and freshness both start from it, so their precedence cannot drift.
func customCommandBaseEnv(atmosConfig *schema.AtmosConfiguration) []string {
	defer perf.Track(atmosConfig, "cmd.customCommandBaseEnv")()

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

// uniqueEnvEntries keeps one KEY=VALUE entry per key: the last value, at the position of the
// key's first entry. Keys compare exactly, as envpkg.UpdateEnvVar compares them.
func uniqueEnvEntries(env []string) []string {
	out := make([]string, 0, len(env))
	index := make(map[string]int, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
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
		if key, value, ok := strings.Cut(entry, "="); ok {
			out[key] = value
		}
	}
	return out
}

// customCommandFreshnessEnvParams groups the inputs of customCommandFreshnessEnv.
type customCommandFreshnessEnvParams struct {
	commandConfig *schema.Command
	step          *schema.Task
	// stepName names the step in render errors.
	stepName string
	// stepEnv is the step's `env:` map after the configured case mapping, the map the step's
	// execution environment is built from.
	stepEnv map[string]string
	// atmosConfig supplies the global atmos.yaml `env` of the base environment (see
	// customCommandBaseEnv).
	atmosConfig *schema.AtmosConfiguration
	declared    freshness.StepDeclarations
	// componentEnv reports that execution exports a custom component's `env` section between the
	// base environment and the command env. That section loads with the component configuration,
	// after freshness is checked.
	componentEnv bool
	// identityEnv reports that execution adds an identity's credentials between the command env
	// and the step env. They are prepared after freshness is checked.
	identityEnv bool
}

// customCommandFreshnessEnv returns the environment a custom command step's inputs.sources and
// artifacts.paths render with as {{ .env.* }}. Its layers and precedence match the step's
// execution environment: the base environment (process env, then the global atmos.yaml `env`),
// then the custom component's `env` section when the command has one, then the command-level
// `env:` list in order (each value rendering with the values before it), then the running
// binary's directory on PATH, then the identity's credentials when the command uses one, then the
// step's own `env:` map (each value rendering with everything before it). The component env and
// identity credentials load only when the step runs, so a key they may set and a later layer does
// not replace is unresolved. A !literal value is
// used exactly as written. A value produced by valueCommand, one that fails to render because it
// needs data loaded later (such as component configuration), and one whose template reads an
// unresolved key are unresolved (see Variables.FreshnessEnv); freshness fails only when a
// pattern's template reads one, even in a branch condition.
func customCommandFreshnessEnv(stepVars *stepPkg.Variables, params *customCommandFreshnessEnvParams) stepPkg.FreshnessEnvResult {
	defer perf.Track(nil, "cmd.customCommandFreshnessEnv")()

	if len(freshness.TemplatedPatterns(params.declared, stepVars.TemplateDelimiters())) == 0 {
		// Every pattern is literal, so the patterns read no env value.
		return stepPkg.FreshnessEnvResult{}
	}
	commandLayer := stepPkg.FreshnessEnvLayer{
		Name:       fmt.Sprintf("command %q env", params.commandConfig.Name),
		Sequential: true,
	}
	for _, v := range params.commandConfig.Env {
		commandLayer.Values = append(commandLayer.Values, stepPkg.FreshnessEnvValue{
			Key:      strings.TrimSpace(v.Key),
			Value:    v.Value,
			Literal:  slices.Contains(v.LiteralFields, "value"),
			Deferred: v.ValueCommand != "",
		})
	}

	literalStep := &schema.WorkflowStep{LiteralFields: params.step.LiteralFields}
	keys := make([]string, 0, len(params.stepEnv))
	for key := range params.stepEnv {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	stepLayer := stepPkg.FreshnessEnvLayer{Name: fmt.Sprintf("step %q env", params.stepName)}
	for _, key := range keys {
		stepLayer.Values = append(stepLayer.Values, stepPkg.FreshnessEnvValue{
			Key:     key,
			Value:   params.stepEnv[key],
			Literal: literalStep.IsLiteralEnv(key),
		})
	}

	// Execution re-adds the running binary's directory to PATH after the command env, since a
	// command env can replace PATH; step env values render with the adjusted PATH. Execution
	// adjusts the first PATH entry of its ordered environment, whatever its case (Windows uses
	// "Path"), so the template environment adjusts the same key.
	base := customCommandBaseEnv(params.atmosConfig)
	pathKey := firstPathKey(base, params.commandConfig.Env)
	commandLayer.Adjust = func(env map[string]string) { ensureBinaryInTemplatePath(env, pathKey) }
	layers := make([]stepPkg.FreshnessEnvLayer, 0, 4)
	if params.componentEnv {
		layers = append(layers, stepPkg.FreshnessEnvLayer{Name: "component env", Opaque: true})
	}
	layers = append(layers, commandLayer)
	if params.identityEnv {
		layers = append(layers, stepPkg.FreshnessEnvLayer{Name: "identity credentials env", Opaque: true})
	}
	layers = append(layers, stepLayer)

	return stepVars.FreshnessEnv(&stepPkg.FreshnessEnvRequest{
		Base:     envSliceToTemplateMap(base),
		Layers:   layers,
		Declared: params.declared,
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

const (
	// The canonical name of the executable search path variable.
	envPathKey = "PATH"
	// The separator between the key and the value of a KEY=VALUE environment entry.
	envKeyValueSep = "="
)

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

// syncTemplatePath copies every PATH entry of the ordered execution environment env, whatever its
// case, into stepVars, so the step templates read the PATH values the step's process receives.
func syncTemplatePath(stepVars *stepPkg.Variables, env []string) {
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, envKeyValueSep); ok && strings.EqualFold(key, envPathKey) {
			stepVars.SetEnv(key, value)
		}
	}
}

// renderCustomCommandFreshness renders a custom command step's inputs.sources and artifacts.paths
// with the step's template data and its freshness environment (see customCommandFreshnessEnv).
// A pattern that reads an unresolved env value fails with ErrFreshnessEnvResolve naming the key.
func renderCustomCommandFreshness(stepVars *stepPkg.Variables, params *customCommandFreshnessEnvParams) (freshness.StepDeclarations, error) {
	defer perf.Track(nil, "cmd.renderCustomCommandFreshness")()

	if len(freshness.TemplatedPatterns(params.declared, stepVars.TemplateDelimiters())) == 0 {
		return params.declared, nil
	}
	env := customCommandFreshnessEnv(stepVars, params)
	return stepVars.FreshnessEnvRenderer(params.stepName, env).Apply(params.declared)
}

// customCommandStepRenderVars returns the variables a custom command step's fields (command,
// output, stack) render with: stepVars with the step's resolved env applied, so a field reads the
// same {{ .env.* }} values as the step's process and its freshness patterns. The env is applied to
// a copy, so a step-only key does not leak into later steps' templates; stepVars is returned
// unchanged when the step has no env.
func customCommandStepRenderVars(stepVars *stepPkg.Variables, stepEnv map[string]string) *stepPkg.Variables {
	if len(stepEnv) == 0 {
		return stepVars
	}
	renderVars := stepVars.Clone()
	for key, value := range stepEnv {
		renderVars.SetEnv(key, value)
	}
	return renderVars
}

// customCommandImageFreshnessParams holds what a custom command step's `artifacts.images` registry
// lookup needs.
type customCommandImageFreshnessParams struct {
	atmosConfig   *schema.AtmosConfiguration
	commandConfig *schema.Command
	step          *schema.Task
	stepName      string
	stepVars      *stepPkg.Variables
	authManager   auth.AuthManager
	identity      string
	when          schema.Condition
	argumentsData map[string]string
	flagsData     map[string]any
	// templateData builds the invocation roots every step's templates see.
	templateData func() map[string]any
	// artifacts are the step's freshness artifacts, with paths already rendered.
	artifacts *schema.Artifacts
}

// customCommandImageFreshness is the outcome of a custom command step's `artifacts.images` preparation.
type customCommandImageFreshness struct {
	// artifacts holds the step's freshness artifacts with the image references rendered.
	artifacts *schema.Artifacts
	// env is the registry environment the step runs with.
	env map[string]string
	// templateData holds the component data loaded for the lookup, or nil when none was loaded.
	templateData map[string]any
}

// prepareCustomCommandImageFreshness renders a custom command step's `artifacts.images` and resolves
// the registry environment the step runs with (command env, identity, step env), with that
// environment exposed as `.env`. The component data and its env load before the lookup; the
// returned template data holds them so the step reuses them, and is nil when they were not loaded.
func prepareCustomCommandImageFreshness(p *customCommandImageFreshnessParams) (customCommandImageFreshness, error) {
	defer perf.Track(p.atmosConfig, "cmd.prepareCustomCommandImageFreshness")()

	p.stepVars.SetTemplateData(p.templateData())
	var preparedData map[string]any
	freshnessEnv := &workflowPkg.CommandStepEnv{
		BaseEnv:           envpkg.MergeGlobalEnv(os.Environ(), p.atmosConfig.Env),
		CommandEnv:        p.commandConfig.Env,
		StepEnv:           customCommandStepEnv(p.atmosConfig, p.step),
		StepLiteralFields: p.step.LiteralFields,
		Resolve:           p.stepVars.ResolveWith,
	}
	opts := &workflowPkg.StepFreshnessOptions{
		AuthManager: p.authManager,
		StepName:    p.stepName,
		Identity:    p.identity,
		Resolve:     p.stepVars.Resolve,
		ResolveWith: p.stepVars.ResolveWith,
		Env:         freshnessEnv,
		When:        p.when,
	}
	if p.commandConfig.Component != nil && p.commandConfig.Component.Type != "" {
		opts.LoadTemplateData = func() error {
			componentConfig, err := resolveCustomComponentConfig(p.commandConfig, p.argumentsData, p.flagsData, p.authManager, custom.EnsureRegistered, e.ExecuteDescribeComponent)
			if err != nil {
				return err
			}
			preparedData = p.templateData()
			preparedData["Component"] = componentConfig
			p.stepVars.SetTemplateData(preparedData)
			freshnessEnv.ComponentEnv = appendComponentEnvVars(nil, componentConfig)
			return nil
		}
	}
	artifacts, env, err := workflowPkg.PrepareStepFreshness(context.Background(), p.artifacts, opts)
	return customCommandImageFreshness{artifacts: artifacts, env: env, templateData: preparedData}, err
}
