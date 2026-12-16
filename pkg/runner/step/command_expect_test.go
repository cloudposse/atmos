package step

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/schema"
)

// countingShellStep builds a shell step whose command appends a line to a counter file on every
// attempt, counts the lines, and prints body with the attempt number substituted for N. The
// counter path reaches the command through the environment, so it needs no quoting.
func countingShellStep(t *testing.T, body, stream string, expectSpec *schema.Expect, retry *schema.RetryConfig) (*schema.WorkflowStep, string) {
	t.Helper()
	counter := filepath.Join(t.TempDir(), "count")
	redirect := ""
	if stream == "stderr" {
		redirect = " >&2"
	}
	command := `echo attempt >> "$EXPECT_COUNTER"; n=0; while read -r _; do n=$((n+1)); done < "$EXPECT_COUNTER"; ` +
		`line="` + body + `"; echo "${line/N/$n}"` + redirect
	return &schema.WorkflowStep{
		Name:    "expect-step",
		Type:    "shell",
		Command: command,
		Output:  "none",
		Env:     map[string]string{"EXPECT_COUNTER": counter},
		Expect:  expectSpec,
		Retry:   retry,
	}, counter
}

func constantRetry(attempts int) *schema.RetryConfig {
	delay := time.Millisecond
	return &schema.RetryConfig{MaxAttempts: &attempts, InitialDelay: &delay, BackoffStrategy: schema.BackoffConstant}
}

func attempts(t *testing.T, counter string) int {
	t.Helper()
	data, err := os.ReadFile(counter)
	require.NoError(t, err)
	return strings.Count(string(data), "attempt")
}

// runRetrying runs the shell handler the way every caller does: under the step's retry policy.
func runRetrying(t *testing.T, step *schema.WorkflowStep) (*StepResult, error) {
	t.Helper()
	handler, ok := Get("shell")
	require.True(t, ok)
	vars := NewVariables()
	var last *StepResult
	err := RunWithStepRetry(context.Background(), step, vars, func(ctx context.Context) error {
		result, execErr := handler.Execute(ctx, step, vars)
		last = result
		return execErr
	})
	return last, err
}

func TestShellExpect(t *testing.T) {
	initShellTestIO(t)

	t.Run("matching stdout succeeds after one attempt", func(t *testing.T) {
		step, counter := countingShellStep(t, "ready-N", "stdout", &schema.Expect{Stdout: []string{"^ready-1$"}}, nil)
		result, err := runRetrying(t, step)
		require.NoError(t, err)
		assert.Equal(t, 1, attempts(t, counter))
		assert.Equal(t, 0, result.Metadata["exit_code"])
	})

	t.Run("a mismatch without retry fails once and keeps the output", func(t *testing.T) {
		step, counter := countingShellStep(t, "booting-N", "stdout", &schema.Expect{Stdout: []string{"ready"}}, nil)
		result, err := runRetrying(t, step)
		require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
		assert.Equal(t, 1, attempts(t, counter), "without retry the step is not repeated")
		require.NotNil(t, result)
		assert.Contains(t, result.Metadata["stdout"], "booting-1")
		assert.Contains(t, result.Metadata, "stderr")
		assert.Contains(t, result.Metadata, "exit_code")

		var withOutput *StepOutputError
		require.ErrorAs(t, err, &withOutput)
		assert.Contains(t, withOutput.Stdout, "booting-1")
	})

	t.Run("a mismatch with retry polls until the output matches", func(t *testing.T) {
		step, counter := countingShellStep(t, "try-N", "stdout", &schema.Expect{Stdout: []string{"^try-3$"}}, constantRetry(5))
		result, err := runRetrying(t, step)
		require.NoError(t, err)
		assert.Equal(t, 3, attempts(t, counter))
		assert.Contains(t, result.Metadata["stdout"], "try-3")
	})

	t.Run("a mismatch with retry gives up when attempts run out", func(t *testing.T) {
		step, counter := countingShellStep(t, "try-N", "stdout", &schema.Expect{Stdout: []string{"^never$"}}, constantRetry(3))
		_, err := runRetrying(t, step)
		require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
		assert.Equal(t, 3, attempts(t, counter))
	})

	t.Run("retry conditions do not gate an expect mismatch", func(t *testing.T) {
		retry := constantRetry(4)
		retry.Conditions = []string{"no-such-text"}
		step, counter := countingShellStep(t, "try-N", "stdout", &schema.Expect{Stdout: []string{"^try-2$"}}, retry)
		_, err := runRetrying(t, step)
		require.NoError(t, err)
		assert.Equal(t, 2, attempts(t, counter))
	})

	t.Run("stderr criteria read stderr only", func(t *testing.T) {
		step, counter := countingShellStep(t, "warm-N", "stderr", &schema.Expect{Stderr: []string{"^warm-2$"}}, constantRetry(4))
		_, err := runRetrying(t, step)
		require.NoError(t, err)
		assert.Equal(t, 2, attempts(t, counter))

		stdoutOnly, _ := countingShellStep(t, "warm-N", "stderr", &schema.Expect{Stdout: []string{"warm"}}, nil)
		_, err = runRetrying(t, stdoutOnly)
		require.ErrorIs(t, err, errUtils.ErrExpectationNotMet, "text on stderr does not satisfy expect.stdout")
	})

	t.Run("output criteria read both streams", func(t *testing.T) {
		for _, stream := range []string{"stdout", "stderr"} {
			step, _ := countingShellStep(t, "hello-N", stream, &schema.Expect{Output: []string{"hello-1"}}, nil)
			_, err := runRetrying(t, step)
			require.NoError(t, err, stream)
		}
	})

	t.Run("a failing command keeps its own error and exit code", func(t *testing.T) {
		step := &schema.WorkflowStep{Name: "fails", Type: "shell", Command: "echo ready; exit 3", Output: "none", Expect: &schema.Expect{Stdout: []string{"ready"}}}
		result, err := runRetrying(t, step)
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrExpectationNotMet)
		assert.Equal(t, 3, result.Metadata["exit_code"])
	})
}

func TestShellExpectValidation(t *testing.T) {
	handler, ok := Get("shell")
	require.True(t, ok)

	tests := []struct {
		name    string
		step    *schema.WorkflowStep
		wantErr error
	}{
		{"command criteria are valid", &schema.WorkflowStep{Command: "echo hi", Expect: &schema.Expect{Stdout: []string{"hi"}}}, nil},
		{"no expect is valid", &schema.WorkflowStep{Command: "echo hi"}, nil},
		{"status is rejected", &schema.WorkflowStep{Command: "echo hi", Expect: &schema.Expect{Status: []int{200}}}, errUtils.ErrExpectFieldUnsupported},
		{"response is rejected", &schema.WorkflowStep{Command: "echo hi", Expect: &schema.Expect{Response: []string{"ok"}}}, errUtils.ErrExpectFieldUnsupported},
		{"an invalid pattern is rejected", &schema.WorkflowStep{Command: "echo hi", Expect: &schema.Expect{Output: []string{"("}}}, errUtils.ErrExpectInvalidPattern},
		{"tty is rejected", &schema.WorkflowStep{Command: "echo hi", Tty: true, Expect: &schema.Expect{Output: []string{"hi"}}}, errUtils.ErrExpectRequiresCapturedOutput},
		{"interactive is rejected", &schema.WorkflowStep{Command: "echo hi", Interactive: true, Expect: &schema.Expect{Output: []string{"hi"}}}, errUtils.ErrExpectRequiresCapturedOutput},
		{"tty without expect is valid", &schema.WorkflowStep{Command: "echo hi", Tty: true}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := handler.Validate(tt.step)
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
		})
	}

	t.Run("execute rejects an invalid expect before running", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran")
		step := &schema.WorkflowStep{Name: "bad", Type: "shell", Command: `echo ran > "$MARKER"`, Env: map[string]string{"MARKER": marker}, Output: "none", Expect: &schema.Expect{Output: []string{"("}}}
		_, err := handler.Execute(context.Background(), step, NewVariables())
		require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
		assert.NoFileExists(t, marker)
	})
}

func TestHTTPStepRejectsCommandExpect(t *testing.T) {
	handler, ok := Get("http")
	require.True(t, ok)
	for name, spec := range map[string]*schema.Expect{
		"stdout": {Stdout: []string{"x"}},
		"stderr": {Stderr: []string{"x"}},
		"output": {Output: []string{"x"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := handler.Validate(&schema.WorkflowStep{URL: "https://example.com", Expect: spec})
			require.ErrorIs(t, err, errUtils.ErrExpectFieldUnsupported)
		})
	}
	require.NoError(t, handler.Validate(&schema.WorkflowStep{URL: "https://example.com", Expect: &schema.Expect{Status: []int{200}}}))
}

func TestShellKnownFieldsIncludeExpect(t *testing.T) {
	handler, ok := Get("shell")
	require.True(t, ok)
	fields, ok := handler.(interface{ KnownFields() []string })
	require.True(t, ok)
	assert.Contains(t, fields.KnownFields(), "expect")
}

func TestRetryPredicateExpectationNotMet(t *testing.T) {
	cfg := &schema.RetryConfig{Conditions: []string{"unrelated"}}
	predicate, err := RetryPredicate(cfg)
	require.NoError(t, err)

	assert.True(t, predicate(errUtils.ErrExpectationNotMet), "an expect mismatch is retried regardless of conditions")
	assert.True(t, predicate(&StepOutputError{Err: errUtils.ErrExpectationNotMet, Stdout: "x"}))
	assert.False(t, predicate(errors.New("plain failure")), "other failures still honor conditions")
	assert.False(t, predicate(context.Canceled), "cancellation is never retried")
}

func TestCheckCommandExpect(t *testing.T) {
	matcher, err := expect.Compile(&schema.Expect{Stdout: []string{"ok"}})
	require.NoError(t, err)
	match := NewStepResult("ok").WithMetadata("stdout", "ok\n").WithMetadata("stderr", "")
	miss := NewStepResult("no").WithMetadata("stdout", "no\n").WithMetadata("stderr", "")

	require.NoError(t, CheckCommandExpect(nil, miss, nil), "a nil matcher accepts everything")
	require.NoError(t, CheckCommandExpect(matcher, match, nil))
	require.ErrorIs(t, CheckCommandExpect(matcher, miss, nil), errUtils.ErrExpectationNotMet)
	require.ErrorIs(t, CheckCommandExpect(matcher, nil, nil), errUtils.ErrExpectationNotMet, "no captured output cannot match")

	runErr := errors.New("boom")
	assert.Equal(t, runErr, CheckCommandExpect(matcher, miss, runErr), "a failed command keeps its error")
}

func TestExecuteExpectedCommandResult(t *testing.T) {
	matcher, err := expect.Compile(&schema.Expect{Output: []string{"^ready$"}})
	require.NoError(t, err)
	run := func(text string) func(stdout, stderr io.Writer) error {
		return func(stdout, _ io.Writer) error {
			_, writeErr := io.WriteString(stdout, text)
			return writeErr
		}
	}

	for _, name := range []string{"named", ""} {
		t.Run("matching output with name "+name, func(t *testing.T) {
			result, execErr := ExecuteExpectedCommandResult(name, matcher, run("ready\n"))
			require.NoError(t, execErr)
			if name != "" {
				assert.Equal(t, "ready", result.Value)
			}
		})
		t.Run("mismatching output with name "+name, func(t *testing.T) {
			_, execErr := ExecuteExpectedCommandResult(name, matcher, run("starting\n"))
			require.ErrorIs(t, execErr, errUtils.ErrExpectationNotMet, "unnamed steps still capture output for expect")
		})
	}

	t.Run("no matcher runs the command as before", func(t *testing.T) {
		_, execErr := ExecuteExpectedCommandResult("plain", nil, run("anything"))
		require.NoError(t, execErr)
	})
}
