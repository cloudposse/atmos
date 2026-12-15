package value

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

func TestPreservedConfigurationNumbers(t *testing.T) {
	for _, tc := range []struct {
		text, expression string
		want             any
		failure          string
	}{
		{"1.0", "x + 1", 2.0, ""},
		{"1.7500", "x + 1", 2.75, ""},
		{"1.20e-1", "x", 0.12, ""},
		{"18446744073709551617", "x - 18446744073709551616", int64(1), ""},
		{"-9223372036854775809", "x + 9223372036854775808", int64(-1), ""},
		{"1.8446744073709551617e+19", "x % 10", int64(7), ""},
		{"9007199254740993.0", "x % 2", int64(1), ""},
		{"0.123456789012345678901", "x", nil, "lose precision"},
		{"-0.00e+15", "x", 0.0, ""},
		{"1e-500", "x", nil, "lose precision"},
		{"1e+500", "x", nil, "float range"},
		{"NaN", "x", nil, "invalid preserved number"},
		{"", "x", nil, "invalid preserved number"},
		{"18446744073709551617", "x", nil, "integer result exceeds"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			got, err := evaluateTestValue(context.Background(), testEvaluation{
				Source:  "x = ctx.vars['numbers'][0]\nreturn " + tc.expression,
				Context: StaticMap{"vars": map[string]any{"numbers": []any{scalar.Number(tc.text)}}},
			})
			if tc.failure != "" {
				require.ErrorContains(t, err, tc.failure)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestPreservedDecimalFractionPadding(t *testing.T) {
	// The padded fraction would exceed big.Rat's adjusted exponent limit.
	token := "5." + strings.Repeat("0", 999677) + "e-324"
	input := StaticMap{"vars": map[string]any{"x": scalar.Number(token)}}
	got, err := evaluateTestValue(context.Background(), testEvaluation{Source: "return ctx.vars['x']", Context: input})
	require.NoError(t, err)
	require.Equal(t, math.SmallestNonzeroFloat64, got)
	require.Equal(t, scalar.Number(token), input["vars"].(map[string]any)["x"])
}
