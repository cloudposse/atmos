package step

import (
	"errors"
	"io"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// unnamedExpectCapture names an unnamed step's capture, so a successful attempt keeps its output.
const unnamedExpectCapture = "expect"

// CompileCommandExpect compiles the command-output criteria of a shell step's `expect:`. It
// returns a nil matcher when the step declares none. HTTP-only criteria (status, response) fail
// with ErrExpectFieldUnsupported, and command criteria on a step that attaches the terminal
// (`tty` or `interactive`) fail with ErrExpectRequiresCapturedOutput, because such a step
// captures no output to match. Every shell execution path calls it, so they agree on what is valid.
func CompileCommandExpect(step *schema.WorkflowStep) (*expect.Matcher, error) {
	defer perf.Track(nil, "step.CompileCommandExpect")()

	if step == nil || step.Expect == nil {
		return nil, nil
	}
	matcher, err := expect.Compile(step.Expect)
	if err != nil {
		return nil, errUtils.Build(err).WithContext("step", step.Name).Err()
	}
	if matcher != nil && (step.Tty || step.Interactive) {
		return nil, errUtils.Build(errUtils.ErrExpectRequiresCapturedOutput).
			WithExplanationf("Step %q attaches the terminal, so Atmos captures no output for `expect` to match.", step.Name).
			WithContext("step", step.Name).
			WithHint("Remove `tty` and `interactive` from the step, or remove `expect`").
			Err()
	}
	return matcher, nil
}

// CheckCommandExpect applies matcher to the output a command attempt captured in result. A
// command that failed keeps its own error. A command that exited 0 but printed output that does
// not match fails with ErrExpectationNotMet, carrying the output so `retry.conditions` and
// diagnostics see it. A nil matcher accepts every output.
func CheckCommandExpect(matcher *expect.Matcher, result *StepResult, runErr error) error {
	defer perf.Track(nil, "step.CheckCommandExpect")()

	if runErr != nil || matcher == nil {
		return runErr
	}
	var stdout, stderr string
	if result != nil {
		stdout, stderr = stepResultOutput(result)
	}
	if err := matcher.Check(stdout, stderr); err != nil {
		return withExpectOutput(err, stdout, stderr)
	}
	return nil
}

// withExpectOutput attaches the attempt's output to an expectation failure.
func withExpectOutput(err error, stdout, stderr string) error {
	var existing *StepOutputError
	if errors.As(err, &existing) {
		return err
	}
	return &StepOutputError{Err: err, Stdout: stdout, Stderr: stderr}
}

// ExecuteExpectedCommandResult runs one attempt of a command step through ExecuteCommandResult and
// then applies matcher to its output. Callers that retry a command step use it per attempt. An
// unnamed step discards its output unless it is captured, and `expect` needs the output of a
// successful attempt, so a step with a matcher always captures it.
func ExecuteExpectedCommandResult(name string, matcher *expect.Matcher, run func(stdout, stderr io.Writer) error, options ...CommandResultOption) (*StepResult, error) {
	defer perf.Track(nil, "step.ExecuteExpectedCommandResult")()

	if matcher != nil && name == "" {
		name = unnamedExpectCapture
	}
	result, runErr := ExecuteCommandResult(name, run, options...)
	return result, CheckCommandExpect(matcher, result, runErr)
}

// expectationNotMet reports whether err is an `expect` mismatch.
func expectationNotMet(err error) bool {
	return errors.Is(err, errUtils.ErrExpectationNotMet)
}
