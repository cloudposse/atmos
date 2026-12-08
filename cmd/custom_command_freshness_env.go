package cmd

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// customCommandBaseEnv returns the environment a custom command step's execution environment
// starts from: the process environment with the global atmos.yaml `env` applied over it, plus the
// running binary. Execution and freshness both start from it, so their precedence cannot drift.
func customCommandBaseEnv(atmosConfig *schema.AtmosConfiguration) []string {
	defer perf.Track(atmosConfig, "cmd.customCommandBaseEnv")()

	// Start with current environment + global env from atmos.yaml to inherit PATH and other variables.
	env := envpkg.MergeGlobalEnv(os.Environ(), atmosConfig.Env)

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
}

// customCommandFreshnessEnv returns the environment a custom command step's inputs.sources and
// artifacts.paths render with as {{ .env.* }}. Its layers and precedence match the step's
// execution environment: the base environment (process env, then the global atmos.yaml `env`),
// then the command-level `env:` list in order (each value rendering with the values before it),
// then the step's own `env:` map (each value rendering with the command env). A !literal value is
// used exactly as written. A value produced by valueCommand, or one that fails to render because
// it needs data loaded later (such as component configuration), holds an unresolved placeholder
// (see Variables.FreshnessEnv), which fails freshness only when a pattern actually reads it.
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

	return stepVars.FreshnessEnv(&stepPkg.FreshnessEnvRequest{
		Base:     envSliceToTemplateMap(customCommandBaseEnv(params.atmosConfig)),
		Layers:   []stepPkg.FreshnessEnvLayer{commandLayer, stepLayer},
		Declared: params.declared,
	})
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
