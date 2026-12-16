package starlark

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

// stageRunner dispatches each stage to the behavior named by its command.
func stageRunner(t *testing.T, stages map[string]func(spec process.TaskSpec) process.Result) *MockRunner {
	t.Helper()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(len(stages)).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		run, ok := stages[spec.Command]
		require.True(t, ok, "unexpected stage %s", spec.Command)
		return run(spec)
	})
	return runner
}

func exitWith(code int) func(process.TaskSpec) process.Result {
	return func(spec process.TaskSpec) process.Result {
		if spec.Streams.Stdin != nil {
			_, _ = io.Copy(io.Discard, spec.Streams.Stdin)
		}
		_, _ = fmt.Fprintf(spec.Streams.Stderr, "stage %s done\n", spec.Command)
		return process.Result{Started: true, ExitCode: code}
	}
}

func TestPipelineConnectsStages(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{
		"produce": func(spec process.TaskSpec) process.Result {
			assert.Nil(t, spec.Streams.Stdin)
			_, isPipe := spec.Streams.Stdout.(*os.File)
			assert.True(t, isPipe, "stages must be connected by operating-system pipes")
			_, _ = io.WriteString(spec.Streams.Stdout, `{"name": "backup"}`)
			return process.Result{Started: true}
		},
		"transform": func(spec process.TaskSpec) process.Result {
			_, isPipe := spec.Streams.Stdin.(*os.File)
			assert.True(t, isPipe)
			data, err := io.ReadAll(spec.Streams.Stdin)
			require.NoError(t, err)
			_, _ = spec.Streams.Stdout.Write(bytes.ToUpper(data))
			_, _ = io.WriteString(spec.Streams.Stderr, "transformed\n")
			return process.Result{Started: true}
		},
	})
	result, err := runSource(t, `r = exec.pipeline([["produce", "--all"], ["transform"]], output="capture")
output = {"stdout": r.stdout, "stderr": r.stderr, "code": r.exit_code, "codes": r.exit_codes, "data": r.data, "type": type(r)}`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.JSONEq(t, `{"stdout": "{\"NAME\": \"BACKUP\"}", "stderr": "transformed\n", "code": 0, "codes": [0, 0], "data": {"NAME": "BACKUP"}, "type": "pipeline_result"}`, result.Value)
}

func TestPipelineFileEndsAndEnvironment(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in.txt"), []byte("from file"), 0o600))
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{
		"first": func(spec process.TaskSpec) process.Result {
			assert.Equal(t, dir, spec.Dir)
			assert.Contains(t, spec.Env, "ADDED=1")
			assert.NotContains(t, spec.Env, "SECRET=inherited")
			data, err := io.ReadAll(spec.Streams.Stdin)
			require.NoError(t, err)
			_, _ = spec.Streams.Stdout.Write(data)
			return process.Result{Started: true}
		},
		"last": func(spec process.TaskSpec) process.Result {
			_, isFile := spec.Streams.Stdout.(*os.File)
			assert.True(t, isFile)
			data, err := io.ReadAll(spec.Streams.Stdin)
			require.NoError(t, err)
			_, _ = spec.Streams.Stdout.Write(append(data, " to file"...))
			return process.Result{Started: true}
		},
	})
	result, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		WorkingDirectory: dir, ProcessEnv: []string{"SECRET=inherited"},
		Source: `output = exec.pipeline([["first"], ["last"]], stdin_file="in.txt", stdout_file="out.txt", mode=0o640, env={"SECRET": None, "ADDED": "1"}).stdout`,
	})
	require.NoError(t, err)
	assert.Empty(t, result.Value)
	content, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "from file to file", string(content))
}

func TestPipelinePipefailWithCheckFalse(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{"a": exitWith(0), "b": exitWith(3), "c": exitWith(5), "d": exitWith(0)})
	result, err := runSource(t, `r = exec.pipeline([["a"], ["b"], ["c"], ["d"]], check=False)
output = [r.exit_code, r.exit_codes]`, WithProcessRunner(runner))
	require.NoError(t, err)
	assert.JSONEq(t, `[5, [0, 3, 5, 0]]`, result.Value)
}

func TestPipelineCheckFailureNamesStages(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{"dump": exitWith(0), "gzip": exitWith(1), "tee": exitWith(2)})
	var stdout, stderr bytes.Buffer
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		Stdout: &stdout, Stderr: &stderr, Source: `exec.pipeline([["dump"], ["gzip", "-9"], ["tee"]], output="capture")`,
	})
	require.ErrorIs(t, err, errUtils.ErrPipelineStageFailed)
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	assert.Contains(t, err.Error(), "stages[1] (gzip) exited with code 1")
	assert.Contains(t, err.Error(), "stages[2] (tee) exited with code 2")
	assert.NotContains(t, err.Error(), "stages[0]")
	formatted := errUtils.Format(err, errUtils.DefaultFormatterConfig())
	assert.Contains(t, formatted, "stage gzip done")
	assert.Empty(t, stderr.String(), "captured stderr must not be streamed")
}

func TestPipelineStreamsStderr(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{
		"a": exitWith(0),
		"b": func(spec process.TaskSpec) process.Result {
			_, _ = io.Copy(spec.Streams.Stdout, spec.Streams.Stdin)
			_, _ = io.WriteString(spec.Streams.Stdout, "final")
			return exitWith(0)(spec)
		},
	})
	var stdout, stderr bytes.Buffer
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{Stdout: &stdout, Stderr: &stderr, Source: `exec.pipeline([["a"], ["b"]])`})
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "final")
	assert.Contains(t, stderr.String(), "stage a done")
	assert.Contains(t, stderr.String(), "stage b done")
}

func TestPipelineStartFailureDoesNotHang(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{
		"producer": func(spec process.TaskSpec) process.Result {
			// The reader never starts; once its pipe end is closed, writing fails instead of blocking.
			_, err := spec.Streams.Stdout.Write(bytes.Repeat([]byte("x"), 4<<20))
			assert.Error(t, err)
			return process.Result{Started: true, ExitCode: 1}
		},
		"missing": func(process.TaskSpec) process.Result {
			return process.Result{ExitCode: -1, Err: fmt.Errorf("%w: executable file not found", errUtils.ErrProcessStartFailed)}
		},
	})
	_, err := runSource(t, `exec.pipeline([["producer"], ["missing"]], check=False)`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrPipelineStageFailed)
	assert.Contains(t, err.Error(), "stages[1] (missing) failed to start: executable file not found")
	assert.NotContains(t, err.Error(), "stages[0]", "check=False accepts a normal non-zero exit")
}

func TestPipelineSignaledStageFailsWithCheckFalse(t *testing.T) {
	t.Parallel()
	runner := stageRunner(t, map[string]func(process.TaskSpec) process.Result{
		"a": func(process.TaskSpec) process.Result {
			return process.Result{Started: true, ExitCode: 137, Signaled: true, Signal: "killed", Err: errUtils.ErrProcessWaitFailed}
		},
	})
	_, err := runSource(t, `exec.pipeline([["a"]], check=False)`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrPipelineStageFailed)
	assert.Contains(t, err.Error(), "stages[0] (a) exited with code 137 (signal: killed)")
}

func TestPipelineTimeoutStopsEveryStage(t *testing.T) {
	t.Parallel()
	block := func(ctx context.Context, spec process.TaskSpec) process.Result {
		<-ctx.Done()
		return process.Result{Started: true, ExitCode: -1, Canceled: true, Err: ctx.Err()}
	}
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(block)
	_, err := runSource(t, `exec.pipeline([["slow", "--forever"], ["slower"]], timeout="50ms")`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), `exec.pipeline: pipeline slow --forever | slower timed out after 50ms`)
}

func TestPipelineArgumentValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, tc := range []struct{ name, source, message string }{
		{"string", `exec.pipeline("a | b")`, "stages must be a list of argv lists"},
		{"empty", `exec.pipeline([])`, "stages must not be empty"},
		{"not a list", `exec.pipeline(42)`, "got int"},
		{"string stage", `exec.pipeline(["a"])`, "stages[0] must be a list of strings, got a string"},
		{"non-list stage", `exec.pipeline([42])`, "stages[0] must be a list of strings, got int"},
		{"empty stage", `exec.pipeline([["a"], []])`, "stages[1] must not be empty"},
		{"non-string argument", `exec.pipeline([["a", 1]])`, "stages[0][1] must be a string"},
		{"invalid output", `exec.pipeline([["a"]], output="loud")`, "output must be"},
		{"invalid timeout", `exec.pipeline([["a"]], timeout="soon")`, "timeout must be a positive duration"},
		{"invalid env", `exec.pipeline([["a"]], env={"A": 1})`, "process env must contain strings or None"},
		{"mode without file", `exec.pipeline([["a"]], mode=0o600)`, "mode applies to stdout_file"},
		{"retry", `exec.pipeline([["a"]], retry={"max_attempts": 2})`, "unexpected keyword argument \"retry\""},
		{"expect", `exec.pipeline([["a"]], expect={"output": ["x"]})`, "unexpected keyword argument \"expect\""},
		{"stdin", `exec.pipeline([["a"]], stdin="data")`, "unexpected keyword argument \"stdin\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := runSource(t, tc.source, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.message)
		})
	}
	for name, source := range map[string]string{
		"missing stdin_file": fmt.Sprintf(`exec.pipeline([["a"]], stdin_file=%q)`, filepath.Join(dir, "missing")),
		"directory stdout":   fmt.Sprintf(`exec.pipeline([["a"]], stdout_file=%q)`, dir),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := runSource(t, source, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
			require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
			assert.True(t, strings.Contains(err.Error(), "stdin_file") || strings.Contains(err.Error(), "stdout_file"))
		})
	}
}
