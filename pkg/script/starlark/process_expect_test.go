package starlark

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	cockroach "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

// outputRunner returns a runner whose successive runs print outputs[i] and exit with codes[i].
func outputRunner(t *testing.T, outputs []string, codes []int) *MockRunner {
	t.Helper()
	runner := NewMockRunner(gomock.NewController(t))
	attempt := 0
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(len(outputs)).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		_, _ = io.WriteString(spec.Streams.Stdout, outputs[attempt])
		_, _ = io.WriteString(spec.Streams.Stderr, "progress\n")
		code := codes[attempt]
		attempt++
		return process.Result{Started: true, ExitCode: code}
	})
	return runner
}

func TestExecExpectMatches(t *testing.T) {
	t.Parallel()
	runner := outputRunner(t, []string{"phase: pending\nstatus: available\n"}, []int{0})
	result, err := runSource(t, `r = exec.run(["aws"], expect={"output": ["/^status: available$/"], "stderr": ["progress"]})
output = r.exit_code`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.Equal(t, "0", result.Value)
}

func TestExecExpectAcceptsSinglePatternString(t *testing.T) {
	t.Parallel()
	runner := outputRunner(t, []string{"status: available\n"}, []int{0})
	result, err := runSource(t, `r = exec.run(["aws"], expect={"stdout": "/^status: available$/", "stderr": "progress", "output": "available"})
output = r.exit_code`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.Equal(t, "0", result.Value)

	runner = outputRunner(t, []string{"status: creating\n"}, []int{0})
	_, err = runSource(t, `exec.run(["aws"], expect={"stdout": "available"})`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
}

func TestExecExpectMismatchFailsWithoutRetry(t *testing.T) {
	t.Parallel()
	runner := outputRunner(t, []string{"status: creating\n"}, []int{0})
	var stdout, stderr bytes.Buffer
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		Stdout: &stdout, Stderr: &stderr,
		Source: `exec.run(["aws"], output="capture", expect={"stdout": ["/^status: available$/"]})`,
	})
	require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	assert.Contains(t, err.Error(), "aws")
}

func TestExecExpectMismatchRetriedOnlyWhenRetrySet(t *testing.T) {
	t.Parallel()
	// The retry conditions do not match the output; a mismatch is retried regardless.
	runner := outputRunner(t, []string{"status: creating\n", "status: available\n"}, []int{0, 0})
	result, err := runSource(t, `r = exec.run(["aws"], expect={"output": ["available"]}, retry={"max_attempts": 3, "initial_delay": "0s", "conditions": ["throttled"]})
output = r.stdout`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.Equal(t, "status: available\n", result.Value)

	// Exhausted retries report the mismatch.
	runner = outputRunner(t, []string{"creating", "creating"}, []int{0, 0})
	_, err = runSource(t, `exec.run(["aws"], expect={"output": ["available"]}, retry={"max_attempts": 2, "initial_delay": "0s"})`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
}

func TestExecExpectAppliesOnlyToZeroExit(t *testing.T) {
	t.Parallel()
	// A non-zero exit accepted by check=False keeps its behavior; expect is not evaluated.
	runner := outputRunner(t, []string{"unrelated"}, []int{4})
	result, err := runSource(t, `output = exec.run(["tool"], check=False, expect={"output": ["available"]}).exit_code`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.Equal(t, "4", result.Value)

	// A failed exit is reported as a failed exit, not as a mismatch.
	runner = outputRunner(t, []string{"unrelated"}, []int{4})
	_, err = runSource(t, `exec.run(["tool"], expect={"output": ["available"]})`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	assert.NotErrorIs(t, err, errUtils.ErrExpectationNotMet)
	assert.Contains(t, err.Error(), "exited with code 4")
}

func TestExecExpectWithStdoutFile(t *testing.T) {
	t.Parallel()
	dest := filepath.Join(t.TempDir(), "out")
	runner := outputRunner(t, []string{"to file"}, []int{0})
	_, err := runSource(t, fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, expect={"stderr": ["progress"]})`, dest), WithProcessRunner(runner))
	require.NoError(t, err)
	for _, field := range []string{"stdout", "output"} {
		_, err := runSource(t, fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, expect={%q: ["x"]})`, dest, field), WithProcessRunner(NewMockRunner(gomock.NewController(t))))
		require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
		assert.Contains(t, err.Error(), "stdout_file")
	}
}

func TestExecExpectArgumentValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, expect, message string
		also                  error
	}{
		{"not a dictionary", `["ready"]`, "expect must be a dictionary", nil},
		{"unknown field", `{"stdot": ["ready"]}`, `unknown expect field "stdot"`, nil},
		{"number instead of pattern", `{"output": 5}`, "invalid expect", nil},
		{"http field", `{"status": [200]}`, "invalid expect", errUtils.ErrExpectFieldUnsupported},
		// An HTTP key is rejected whatever its value: None or an empty list would otherwise decode to
		// no criteria and run the command with no expectation at all.
		{"http status None", `{"status": None}`, "expect.status", errUtils.ErrExpectFieldUnsupported},
		{"http status empty list", `{"status": []}`, "expect.status", errUtils.ErrExpectFieldUnsupported},
		{"http response None", `{"response": None}`, "expect.response", errUtils.ErrExpectFieldUnsupported},
		{"http response empty list", `{"output": [], "response": []}`, "expect.response", errUtils.ErrExpectFieldUnsupported},
		{"invalid pattern", `{"output": ["("]}`, "invalid expect", errUtils.ErrExpectInvalidPattern},
		{"None pattern entry", `{"output": [None]}`, "expect.output[0] must be a string, got NoneType", nil},
		{"numeric pattern entry", `{"stdout": ["ok", 5]}`, "expect.stdout[1] must be a string, got int", nil},
		{"None pattern field", `{"stderr": None}`, "expect.stderr must be a string or a list of strings", nil},
		{"nested list entry", `{"output": [["a"]]}`, "expect.output[0] must be a string, got list", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := runSource(t, `exec.run(["tool"], expect=`+tc.expect+`)`, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
			require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
			assert.Contains(t, err.Error(), tc.message)
			if tc.also != nil {
				require.ErrorIs(t, err, tc.also)
			}
		})
	}
	// An empty dictionary, or empty pattern lists, declare no criteria.
	for _, criteria := range []string{`{}`, `{"output": []}`, `{"stdout": (), "stderr": []}`} {
		runner := outputRunner(t, []string{"anything"}, []int{0})
		_, err := runSource(t, `exec.run(["tool"], expect=`+criteria+`)`, WithProcessRunner(runner))
		require.NoError(t, err, criteria)
	}
}

// TestExecExpectUnknownFieldListsValidFields verifies that a misspelled expect key fails before
// any decoding, naming the key and listing the fields exec.run accepts, so a typo never silently
// removes a check.
func TestExecExpectUnknownFieldListsValidFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ expect, field string }{
		{`{"stdot": ["ready"]}`, `"stdot"`},
		{`{"output": ["ok"], "stderrr": "warn"}`, `"stderrr"`},
		{`{1: ["ready"]}`, `1`},
	} {
		_, err := runSource(t, `exec.run(["tool"], expect=`+tc.expect+`)`, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
		require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument, tc.expect)
		assert.Contains(t, err.Error(), "unknown expect field "+tc.field, tc.expect)
		assert.Contains(t, strings.Join(cockroach.GetAllDetails(err), "\n"), "Valid expect fields: stdout, stderr, output.", tc.expect)
	}
}
