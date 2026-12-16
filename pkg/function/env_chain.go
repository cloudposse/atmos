package function

import (
	"fmt"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
)

// EnvEvaluator evaluates one !env expression, such as "!env NAME default".
type EnvEvaluator func(expression string) (string, error)

// EnvChainOption configures ResolveEnvChain.
type EnvChainOption func(*envChainConfig)

type envChainConfig struct {
	admit func(encodedValue, expression string) error
}

// WithNestedAdmission checks every !env reference found in a value before it is evaluated. It receives the
// value that holds the reference, as stored (so the caller can recover where the value came from), and the
// reference expression. An error stops the chain, so a reference that came from a less trusted origin than
// the expression that led to it is never looked up.
func WithNestedAdmission(admit func(encodedValue, expression string) error) EnvChainOption {
	defer perf.Track(nil, "function.WithNestedAdmission")()

	return func(c *envChainConfig) {
		c.admit = admit
	}
}

// ResolveEnvChain evaluates an !env expression and follows the !env references that its value holds.
// An entry of a component's env section can itself be an !env function that reads another entry, so
// "!env FIRST" with FIRST set to "!env SECOND" continues with SECOND until the value is not an !env
// reference. A reference to a variable already on the chain is a cycle and fails with an error that
// names the chain, such as "FIRST -> SECOND -> FIRST".
func ResolveEnvChain(expression string, evaluate EnvEvaluator, opts ...EnvChainOption) (string, error) {
	defer perf.Track(nil, "function.ResolveEnvChain")()

	var config envChainConfig
	for _, opt := range opts {
		opt(&config)
	}

	// Evaluate first so a malformed expression fails with the evaluator's own error, as it did before
	// chains were followed; the name is only needed once the value turns out to be another !env.
	value, err := evaluate(expression)
	if err != nil {
		return "", err
	}
	name, err := envExpressionName(expression)
	if err != nil {
		return "", err
	}
	chain := []string{name}
	for err == nil {
		next, nested := nestedEnvExpression(value)
		if !nested {
			return value, nil
		}
		if name, err = envExpressionName(next); err != nil {
			return "", err
		}
		chain = append(chain, name)
		if slices.Contains(chain[:len(chain)-1], name) {
			return "", fmt.Errorf("%w: %s", errUtils.ErrYamlFuncEnvCycle, strings.Join(chain, " -> "))
		}
		if config.admit != nil {
			if err = config.admit(value, next); err != nil {
				return "", err
			}
		}
		value, err = evaluate(next)
	}
	return "", err
}

// envExpressionName returns the variable name an !env expression reads.
func envExpressionName(expression string) (string, error) {
	args := strings.TrimPrefix(strings.TrimSpace(expression), YAMLTag(TagEnv))
	name, _, err := parseEnvArgs(args)
	return name, err
}

// nestedEnvExpression returns the !env expression a value holds when the whole value is an !env function.
func nestedEnvExpression(value string) (string, bool) {
	source, tagged := yamlsource.Decode(value)
	if !tagged || yamlsource.Embedded(value) || source.Tag != YAMLTag(TagEnv) {
		return "", false
	}
	return source.Expression(), true
}
