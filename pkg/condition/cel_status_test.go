package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCELStatusReferenceIgnoresStringLiterals verifies that only a real `status` identifier makes a
// CEL condition opt out of the implicit success gate. Text inside a string literal, such as the
// value in `env['MODE'] == 'status'`, is data and must not count as a lifecycle reference.
func TestCELStatusReferenceIgnoresStringLiterals(t *testing.T) {
	tests := []struct {
		name     string
		expr     string
		mentions bool
	}{
		{name: "bare status identifier", expr: `status == "failure"`, mentions: true},
		{name: "status identifier next to a literal", expr: `status != "success" || component == "status"`, mentions: true},
		{name: "absolute status reference", expr: `.status == env['status']`, mentions: true},
		{name: "absolute status reference after an operator", expr: `env['MODE'] == 'x' || .status == "failure"`, mentions: true},
		{name: "status field of a map value", expr: `answers['MODE'].status == "x"`, mentions: false},
		{name: "status field selected after whitespace", expr: `env .status == "ready"`, mentions: false},
		{name: "absolute status only inside a literal", expr: `env['MODE'] == '.status'`, mentions: false},
		{name: "double-quoted literal", expr: `env['MODE'] == "status"`, mentions: false},
		{name: "single-quoted literal", expr: `env["MODE"] == 'status'`, mentions: false},
		{name: "escaped quote inside literal", expr: `component == "a \"status\" b"`, mentions: false},
		{name: "triple-quoted literal", expr: `component == """status"""`, mentions: false},
		{name: "raw literal", expr: `component == r'status\d'`, mentions: false},
		{name: "no status at all", expr: `component == "vpc" && stack != "dev"`, mentions: false},
		{name: "comment with apostrophe before status", expr: "// don't skip cleanup\nstatus == \"failure\"", mentions: true},
		{name: "comment with apostrophe before status, CRLF", expr: "// it's the cleanup\r\nstatus == \"failure\"", mentions: true},
		{name: "status only inside a comment", expr: "// status is ignored here\ncomponent == \"vpc\"", mentions: false},
		{name: "slashes inside a literal are not a comment", expr: `component == "a//'b" || status == "failure"`, mentions: true},
		{name: "slashes inside a literal keep the next literal quoted", expr: `component == "a//b" && stack == 'status'`, mentions: false},
		{name: "comment ends at LF, not a lone CR", expr: "//\r'\nstatus == \"failure\"", mentions: true},
		{name: "slashes inside an escaped field name", expr: "env.`a//b` == \"yes\" || status == \"failure\"", mentions: true},
		{name: "slashes inside bracket access", expr: `env["a//b"] == "yes" || status == "failure"`, mentions: true},
		{name: "escaped field name that contains status", expr: "env.`a status` == \"yes\"", mentions: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			condition, err := New(tt.expr)
			require.NoError(t, err)
			assert.Equal(t, tt.mentions, condition.MentionsLifecycleStatus())
		})
	}
}

// TestCELStatusLiteralKeepsImplicitSuccessGate checks the runtime effect: after an earlier failure,
// a condition that only compares an environment value to the text "status" is skipped, while a
// condition that reads the real status still runs.
func TestCELStatusLiteralKeepsImplicitSuccessGate(t *testing.T) {
	ctx := Context{Status: PredicateFailure, Env: map[string]string{"MODE": "status"}}

	literal, err := New(`env['MODE'] == 'status'`)
	require.NoError(t, err)
	ok, err := literal.EvaluateWithImplicitSuccessE(ctx)
	require.NoError(t, err)
	assert.False(t, ok, "a quoted status value must not bypass the success gate")

	real, err := New(`status == "failure"`)
	require.NoError(t, err)
	ok, err = real.EvaluateWithImplicitSuccessE(ctx)
	require.NoError(t, err)
	assert.True(t, ok, "a real status reference must run after a failure")

	commented, err := New("// don't skip cleanup\nstatus == \"failure\"")
	require.NoError(t, err)
	ok, err = commented.EvaluateWithImplicitSuccessE(ctx)
	require.NoError(t, err)
	assert.True(t, ok, "a quote inside a comment must not hide the status reference after it")

	absolute, err := New(`.status == env['status']`)
	require.NoError(t, err)
	ok, err = absolute.EvaluateWithImplicitSuccessE(Context{Status: PredicateFailure, Env: map[string]string{"status": "failure"}})
	require.NoError(t, err)
	assert.True(t, ok, "an absolute .status reference must run after a failure")
}

// TestCELIdentifierDetectionKeepsBracketAndDottedAccess guards the other users of the identifier
// scan: dotted freshness facts and bracket map access must still be found, and quoted copies of
// them must not.
func TestCELIdentifierDetectionKeepsBracketAndDottedAccess(t *testing.T) {
	assert.True(t, celMentionsIdentifier(`checksum.changed`, "checksum"))
	assert.False(t, celMentionsIdentifier(`component == "checksum.changed"`, "checksum"))
	assert.True(t, celMentionsIdentifier(`answers["derived"] == "yes"`, "answers.derived"))
	assert.True(t, celMentionsIdentifier(`answers.derived == "yes"`, "answers.derived"))
	assert.True(t, celMentionsIdentifier("answers.`derived` == \"yes\"", "answers.derived"))
	// Escaped names that are not plain identifiers stay distinct from other fields.
	assert.False(t, celMentionsIdentifier("answers.`a-b` == \"yes\"", "answers.a_b"))
	assert.False(t, celMentionsIdentifier("answers.`a b` == \"yes\"", "answers.a_b"))
	assert.True(t, celMentionsIdentifier("answers.`a-b` == \"yes\"", "answers"))
	// Bracket access inside a literal or a comment is data, not an access.
	assert.False(t, celMentionsIdentifier(`env['MODE'] == 'answers["b"]'`, "answers.b"))
	assert.False(t, celMentionsIdentifier("// answers[\"b\"]\ncomponent == \"vpc\"", "answers.b"))
	assert.True(t, celMentionsIdentifier(`env['MODE'] == 'x' && answers["b"] == "yes"`, "answers.b"))
	assert.False(t, celMentionsIdentifier(`myanswers["b"] == "yes"`, "answers.b"))
	assert.False(t, celMentionsIdentifier(`component == "answers.derived"`, "answers.derived"))
	// An absolute reference after the keyword in reads the variable; after another word it selects a field.
	assert.True(t, celMentionsIdentifier(`"prod" in .tags`, "tags"))
	assert.False(t, celMentionsIdentifier(`labels .tags == "x"`, "tags"))
}
