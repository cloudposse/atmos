package cmd

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// customCommandFreshnessEnvParams groups the inputs of customCommandFreshnessEnv.
type customCommandFreshnessEnvParams struct {
	commandConfig *schema.Command
	step          *schema.Task
	// stepEnv is the step's `env:` map after the configured case mapping, the map the step's
	// execution environment is built from.
	stepEnv map[string]string
	// conditionEnv is the process environment with the command-level `env:` values written over it.
	conditionEnv map[string]string
	declared     freshness.StepDeclarations
}

// customCommandFreshnessEnv returns the environment a custom command step's inputs.sources and
// artifacts.paths render with as {{ .env.* }}. Its layers and precedence match the step's
// execution environment: the process environment, then the command-level `env:` list (each value
// rendering with the values before it), then the step's own `env:` map. A !literal value is used
// exactly as written, and a value produced by valueCommand is left out, since running it belongs
// to the step. Only the values the patterns read are rendered (see Variables.FreshnessEnv), so a
// value that depends on data loaded later, such as component configuration, never renders here
// unless a pattern needs it.
func customCommandFreshnessEnv(stepVars *stepPkg.Variables, params *customCommandFreshnessEnvParams) (map[string]string, error) {
	defer perf.Track(nil, "cmd.customCommandFreshnessEnv")()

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
	stepLayer := stepPkg.FreshnessEnvLayer{Name: fmt.Sprintf("step %q env", params.step.Name)}
	for _, key := range keys {
		stepLayer.Values = append(stepLayer.Values, stepPkg.FreshnessEnvValue{
			Key:     key,
			Value:   params.stepEnv[key],
			Literal: literalStep.IsLiteralEnv(key),
		})
	}

	return stepVars.FreshnessEnv(&stepPkg.FreshnessEnvRequest{
		Base:     params.conditionEnv,
		Layers:   []stepPkg.FreshnessEnvLayer{commandLayer, stepLayer},
		Declared: params.declared,
	})
}
