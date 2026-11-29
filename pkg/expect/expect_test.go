package expect

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guard: these tests reference the command fields of schema.Expect.
var _ = schema.Expect{Stdout: nil, Stderr: nil, Output: nil}

func TestCompileReturnsNilWithoutCommandCriteria(t *testing.T) {
	for _, e := range []*schema.Expect{nil, {}} {
		m, err := Compile(e)
		require.NoError(t, err)
		assert.Nil(t, m)
		assert.True(t, m.Matches("anything", ""))
		require.NoError(t, m.Check("anything", ""))
	}
}

func TestCompileRejectsHTTPFields(t *testing.T) {
	_, err := Compile(&schema.Expect{Status: []int{200}})
	require.ErrorIs(t, err, errUtils.ErrExpectFieldUnsupported)
	assert.Contains(t, errUtils.Format(err, errUtils.DefaultFormatterConfig()), "expect.status")
	_, err = Compile(&schema.Expect{Response: []string{"ok"}})
	require.ErrorIs(t, err, errUtils.ErrExpectFieldUnsupported)
}

func TestCompileRejectsInvalidAndEmptyPatterns(t *testing.T) {
	_, err := Compile(&schema.Expect{Output: []string{"("}})
	require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
	_, err = Compile(&schema.Expect{Stdout: []string{"//"}})
	require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
	for _, blank := range []string{"", "   ", "\t", "\n", " \r\n", "//\n"} {
		_, err = Compile(&schema.Expect{Stdout: []string{blank}})
		require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern, "%q", blank)
	}
}

// TestPatternsKeepLiteralSpaces verifies that spaces and tabs are part of the pattern, while a
// trailing line terminator (for example from a YAML block scalar) is not.
func TestPatternsKeepLiteralSpaces(t *testing.T) {
	tests := []struct {
		pattern, stdout string
		want            bool
	}{
		{" ready ", "ready", false},
		{" ready ", "is ready now", true},
		{"/ ready /", "ready", false},
		{"/ ready /", "is ready now", true},
		{"\tready", "ready", false},
		{"^ready$\n", "ready\n", true},
		{"/^ready$/\r\n", "ready\n", true},
	}
	for _, tc := range tests {
		m, err := Compile(&schema.Expect{Stdout: []string{tc.pattern}})
		require.NoError(t, err, "%q", tc.pattern)
		assert.Equal(t, tc.want, m.Matches(tc.stdout, ""), "pattern %q against %q", tc.pattern, tc.stdout)
	}
}

func TestMatchesLineAnchorsAndStreams(t *testing.T) {
	tests := []struct {
		name           string
		expect         schema.Expect
		stdout, stderr string
		want           bool
	}{
		{"anchored line with trailing newline", schema.Expect{Output: []string{"/^available$/"}}, "pending\navailable\n", "", true},
		{"anchored line absent", schema.Expect{Output: []string{"/^available$/"}}, "unavailable\n", "", false},
		{"stdout only ignores stderr", schema.Expect{Stdout: []string{"ready"}}, "", "ready", false},
		{"stderr only", schema.Expect{Stderr: []string{"^warn"}}, "", "warn: x", true},
		{"output spans both streams", schema.Expect{Output: []string{"^done$"}}, "start", "done", true},
		{"any pattern in a list", schema.Expect{Stdout: []string{"nope", "yes"}}, "yes", "", true},
		{"every list must match", schema.Expect{Stdout: []string{"a"}, Stderr: []string{"b"}}, "a", "", false},
		{"every list matched", schema.Expect{Stdout: []string{"a"}, Stderr: []string{"b"}}, "a", "b", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Compile(&tc.expect)
			require.NoError(t, err)
			assert.Equal(t, tc.want, m.Matches(tc.stdout, tc.stderr))
			if tc.want {
				require.NoError(t, m.Check(tc.stdout, tc.stderr))
			} else {
				require.ErrorIs(t, m.Check(tc.stdout, tc.stderr), errUtils.ErrExpectationNotMet)
			}
		})
	}
}

func TestCheckNamesStreamWithoutLeakingOutput(t *testing.T) {
	m, err := Compile(&schema.Expect{Stderr: []string{"/^ok$/"}})
	require.NoError(t, err)
	err = m.Check("", "secret-value")
	require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
	formatted := errUtils.Format(err, errUtils.DefaultFormatterConfig())
	assert.Contains(t, formatted, "expect.stderr")
	assert.NotContains(t, formatted, "secret-value")
}

func TestCompileOutputPattern(t *testing.T) {
	m, err := CompileOutputPattern("Forwarding from")
	require.NoError(t, err)
	assert.True(t, m.Matches("", "Forwarding from 127.0.0.1:8080"))
	assert.False(t, m.Matches("starting", ""))
}

func TestJoinOutputKeepsStreamsOnSeparateLines(t *testing.T) {
	assert.Equal(t, "a\nb", joinOutput("a", "b"))
	assert.Equal(t, "a\nb", joinOutput("a\n", "b"))
	assert.Equal(t, "a", joinOutput("a", ""))
	assert.Equal(t, "b", joinOutput("", "b"))
}
