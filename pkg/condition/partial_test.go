package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMayHoldWithUnknownsE checks the startup question for a step whose freshness facts are not
// computed yet: can its condition still be true on the success path?
func TestMayHoldWithUnknownsE(t *testing.T) {
	freshness := []string{"checksum", "timestamp", "preconditions", "sources", "artifacts"}
	tests := []struct {
		name string
		when any
		want bool
	}{
		{name: "failure-only freshness condition", when: `!cel status == "failure" && checksum.changed`, want: false},
		{name: "failure or freshness", when: `!cel status == "failure" || checksum.changed`, want: true},
		{name: "freshness only", when: `!cel checksum.changed`, want: true},
		{name: "known false guard with freshness", when: `!cel stack == "other" && checksum.changed`, want: false},
		{name: "known true guard with freshness", when: `!cel stack == "dev" && checksum.changed`, want: true},
		{name: "negated freshness stays unknown", when: `!cel !checksum.changed`, want: true},
		{name: "plain success predicate", when: "success", want: true},
		{name: "failure predicate", when: "failure", want: false},
		{name: "all with failure predicate", when: map[string]any{"all": []any{"failure", "!cel checksum.changed"}}, want: false},
		{name: "any with failure predicate", when: map[string]any{"any": []any{"failure", "!cel checksum.changed"}}, want: true},
		{name: "not of failure predicate", when: map[string]any{"not": "failure"}, want: true},
	}
	ctx := Context{Status: PredicateSuccess, Stack: "dev"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := New(tt.when)
			require.NoError(t, err)
			got, err := c.MayHoldWithUnknownsE(ctx, freshness...)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestMayHoldWithUnknownsEReportsErrors keeps runtime errors that don't depend on an unknown
// visible during the startup check. Inside one CEL expression, `error && unknown` is unknown, as
// CEL defines it: at runtime `error && false` is false, so that error is not certain yet.
func TestMayHoldWithUnknownsEReportsErrors(t *testing.T) {
	c, err := New(map[string]any{"all": []any{"!cel env['MISSING'] == 'yes'", "!cel checksum.changed"}})
	require.NoError(t, err)
	_, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
	require.Error(t, err)

	absorbed, err := New(`!cel env['MISSING'] == 'yes' && checksum.changed`)
	require.NoError(t, err)
	ok, err := absorbed.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
	require.NoError(t, err)
	assert.True(t, ok)
}

// TestMayHoldWithUnknownsEEmptyCondition matches EvaluateWithImplicitSuccessE for an unset condition.
func TestMayHoldWithUnknownsEEmptyCondition(t *testing.T) {
	var c Condition
	ok, err := c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = c.MayHoldWithUnknownsE(Context{Status: PredicateFailure}, "checksum")
	require.NoError(t, err)
	assert.False(t, ok)
}
