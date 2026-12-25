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

// TestMayHoldWithUnknownsEErrorAfterUnknownBranch reports no error for a branch that full
// evaluation may never reach: an earlier unknown branch can decide `all` (false) or `any` (true).
func TestMayHoldWithUnknownsEErrorAfterUnknownBranch(t *testing.T) {
	tests := []struct {
		name        string
		kind        string
		checksum    bool
		wantSkipped bool
	}{
		{name: "all stops at a false checksum", kind: "all", checksum: false, wantSkipped: true},
		{name: "any stops at a true checksum", kind: "any", checksum: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := New(map[string]any{tt.kind: []any{"!cel checksum.changed", "!cel env['MISSING'] == 'yes'"}})
			require.NoError(t, err)
			ok, err := c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
			require.NoError(t, err)
			assert.True(t, ok)

			// Full evaluation with the fact known never reaches the failing branch.
			runs, err := c.EvaluateWithImplicitSuccessE(Context{Status: PredicateSuccess, ChecksumChanged: tt.checksum})
			require.NoError(t, err)
			assert.Equal(t, !tt.wantSkipped, runs)
		})
	}

	// A possible error stays possible through enclosing operators, so a later false branch or a
	// negation never turns it into a known false that skips a step full evaluation fails on.
	nested := []struct {
		name string
		spec map[string]any
	}{
		{name: "all after a possibly failing any", spec: map[string]any{"all": []any{
			map[string]any{"any": []any{"!cel checksum.changed", "!cel env['MISSING'] == 'yes'"}},
			"!cel false",
		}}},
		{name: "negated any after a possibly failing all", spec: map[string]any{"not": map[string]any{"any": []any{
			map[string]any{"all": []any{"!cel checksum.changed", "!cel env['MISSING'] == 'yes'"}},
			"!cel true",
		}}}},
	}
	for _, tt := range nested {
		t.Run(tt.name, func(t *testing.T) {
			c, err := New(tt.spec)
			require.NoError(t, err)
			ok, err := c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
			require.NoError(t, err)
			assert.True(t, ok, "full evaluation can fail, so the step must not be skipped early")
		})
	}

	// Inside one CEL expression `error && unknown` is unknown; the error some fact values reach is
	// still found, so a later false branch does not skip the step early.
	c, err := New(map[string]any{"all": []any{"!cel env['MISSING'] == 'yes' && checksum.changed", "!cel false"}})
	require.NoError(t, err)
	ok, err := c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
	require.NoError(t, err)
	assert.True(t, ok, "full evaluation fails when checksum.changed is true")
	_, err = c.EvaluateWithImplicitSuccessE(Context{Status: PredicateSuccess, ChecksumChanged: true})
	require.Error(t, err)

	// List facts cannot be probed with every value, so an expression that reads one may still fail.
	for _, fact := range []string{"sources", "artifacts"} {
		c, err = New(map[string]any{"all": []any{"!cel env['MISSING'] == 'yes' && " + fact + " != []", "!cel false"}})
		require.NoError(t, err)
		ok, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum", "sources", "artifacts")
		require.NoError(t, err)
		assert.True(t, ok, "full evaluation fails once %s is not empty", fact)
	}
	_, err = c.EvaluateWithImplicitSuccessE(Context{Status: PredicateSuccess, Artifacts: []FileFact{{Path: "out.txt"}}})
	require.Error(t, err)

	// An unknown ternary guard leaves both branches unvisited, so the list fact is found in the
	// expression, not the residual.
	c, err = New(map[string]any{"all": []any{"!cel checksum.changed ? (env['MISSING'] == 'yes' && sources != []) : false", "!cel false"}})
	require.NoError(t, err)
	ok, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum", "sources", "artifacts")
	require.NoError(t, err)
	assert.True(t, ok, "full evaluation fails when checksum.changed is true and sources is not empty")
	_, err = c.EvaluateWithImplicitSuccessE(Context{Status: PredicateSuccess, ChecksumChanged: true, Sources: []FileFact{{Path: "in.txt"}}})
	require.Error(t, err)

	// A boolean-only ternary is still probed and decided early.
	c, err = New(map[string]any{"all": []any{"!cel checksum.changed ? true : false", "!cel false"}})
	require.NoError(t, err)
	ok, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum", "sources", "artifacts")
	require.NoError(t, err)
	assert.False(t, ok)

	// A branch that can only be false or true, never an error, is still decided early.
	c, err = New(map[string]any{"all": []any{"!cel checksum.changed", "!cel false"}})
	require.NoError(t, err)
	ok, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum", "sources", "artifacts")
	require.NoError(t, err)
	assert.False(t, ok)

	// A failing branch before the unknown one is reached whatever the facts are.
	c, err = New(map[string]any{"any": []any{"!cel env['MISSING'] == 'yes'", "!cel checksum.changed"}})
	require.NoError(t, err)
	_, err = c.MayHoldWithUnknownsE(Context{Status: PredicateSuccess}, "checksum")
	require.Error(t, err)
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
