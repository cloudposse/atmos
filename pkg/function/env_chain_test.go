package function

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
)

var errEnvLookup = errors.New("lookup failed")

// envSource encodes a tagged value the way the stack loader stores it.
func envSource(tag, argument string) string {
	return yamlsource.Source{Tag: tag, Argument: argument}.Encode()
}

func fakeEnv(values map[string]string) EnvEvaluator {
	return func(expression string) (string, error) {
		name, err := envExpressionName(expression)
		if err != nil {
			return "", err
		}
		if name == "BROKEN" {
			return "", errEnvLookup
		}
		return values[name], nil
	}
}

func TestResolveEnvChain(t *testing.T) {
	values := map[string]string{
		"PLAIN":    "plain-value",
		"FIRST":    envSource("!env", "SECOND"),
		"SECOND":   envSource("!env", "THIRD default"),
		"THIRD":    "end",
		"SELF":     envSource("!env", "SELF"),
		"LOOP_A":   envSource("!env", "LOOP_B"),
		"LOOP_B":   envSource("!env", "LOOP_A"),
		"TO_ERROR": envSource("!env", "BROKEN"),
		"OTHER":    envSource("!exec", "echo hi"),
		"EMBED":    "prefix-" + envSource("!env", "PLAIN"),
		"BAD_NEXT": envSource("!env", ""),
	}

	tests := []struct {
		name       string
		expression string
		want       string
		wantErr    error
		wantChain  string
	}{
		{name: "plain value", expression: "!env PLAIN", want: "plain-value"},
		{name: "chain resolves to its end", expression: "!env FIRST", want: "end"},
		{name: "value of another function is returned for later evaluation", expression: "!env OTHER", want: values["OTHER"]},
		{name: "embedded reference is returned for later evaluation", expression: "!env EMBED", want: values["EMBED"]},
		{name: "self reference is a cycle", expression: "!env SELF", wantErr: errUtils.ErrYamlFuncEnvCycle, wantChain: "SELF -> SELF"},
		{name: "two entries form a cycle", expression: "!env LOOP_A", wantErr: errUtils.ErrYamlFuncEnvCycle, wantChain: "LOOP_A -> LOOP_B -> LOOP_A"},
		{name: "lookup error is returned", expression: "!env TO_ERROR", wantErr: errEnvLookup},
		{name: "invalid expression", expression: "!env", wantErr: ErrInvalidArguments},
		{name: "invalid nested expression", expression: "!env BAD_NEXT", wantErr: ErrInvalidArguments},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveEnvChain(tc.expression, fakeEnv(values))
			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				assert.Contains(t, err.Error(), tc.wantChain)
				assert.Empty(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestResolveEnvChainKeepsEvaluatorErrorForMalformedExpression proves a malformed expression such as a
// bare "!env" fails with the evaluator's own error, not with an argument-parsing error from the chain.
func TestResolveEnvChainKeepsEvaluatorErrorForMalformedExpression(t *testing.T) {
	errMalformed := errors.New("malformed !env")
	calls := 0
	evaluate := func(string) (string, error) {
		calls++
		return "", errMalformed
	}

	_, err := ResolveEnvChain("!env", evaluate)

	require.ErrorIs(t, err, errMalformed)
	assert.Equal(t, 1, calls)
}

// TestResolveEnvChainAdmitsEveryNestedReference proves the admission callback runs for each nested link,
// receives the value that holds the reference, and stops the chain before the denied link is evaluated.
func TestResolveEnvChainAdmitsEveryNestedReference(t *testing.T) {
	values := map[string]string{
		"FIRST":  envSource("!env", "SECOND"),
		"SECOND": envSource("!env", "THIRD"),
		"THIRD":  "end",
	}
	errDenied := errors.New("denied")

	var admitted []string
	got, err := ResolveEnvChain("!env FIRST", fakeEnv(values), WithNestedAdmission(func(value, expression string) error {
		admitted = append(admitted, expression)
		assert.NotEmpty(t, value)
		return nil
	}))
	require.NoError(t, err)
	assert.Equal(t, "end", got)
	assert.Equal(t, []string{"!env SECOND", "!env THIRD"}, admitted)

	evaluated := 0
	counting := func(expression string) (string, error) {
		evaluated++
		return fakeEnv(values)(expression)
	}
	got, err = ResolveEnvChain("!env FIRST", counting, WithNestedAdmission(func(_, expression string) error {
		if expression == "!env THIRD" {
			return errDenied
		}
		return nil
	}))
	require.ErrorIs(t, err, errDenied)
	assert.Empty(t, got)
	assert.Equal(t, 2, evaluated, "the denied reference is never evaluated")
}
