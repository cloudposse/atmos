package cmd

import (
	"fmt"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// customCommandFreshnessEnv returns the environment a custom command step's inputs.sources and
// artifacts.paths render with as {{ .env.* }}. It starts from conditionEnv (the process
// environment with the command-level `env:` values written over it) and replaces each templated
// command-level value with its rendered result, resolved in declaration order with the same
// variables and template data the step's command uses. A !literal value is used exactly as
// written. Values produced by valueCommand are left out, since running them belongs to the step.
// A value that fails to render returns an error wrapping ErrFreshnessEnvResolve.
func customCommandFreshnessEnv(stepVars *stepPkg.Variables, commandConfig *schema.Command, conditionEnv map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "cmd.customCommandFreshnessEnv")()

	env := stepVars.UntemplatedValues(conditionEnv)
	delims := stepVars.TemplateDelimiters()
	for _, v := range commandConfig.Env {
		key := strings.TrimSpace(v.Key)
		switch {
		case v.ValueCommand != "":
			continue
		case slices.Contains(v.LiteralFields, "value") || !delims.Contains(v.Value):
			env[key] = v.Value
		default:
			value, err := stepVars.ResolveWith(v.Value, env)
			if err != nil {
				return nil, fmt.Errorf("%w: command %q env %q: %w", errUtils.ErrFreshnessEnvResolve, commandConfig.Name, key, err)
			}
			env[key] = value
		}
	}
	return env, nil
}
