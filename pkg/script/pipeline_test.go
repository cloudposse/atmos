package script

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	cockroach "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestEditProcessEnvironment(t *testing.T) {
	t.Parallel()
	env := EditProcessEnvironment(
		[]string{"PGPASSWORD=a", "KEEP=1", "PGPASSWORD=b", "OVERRIDE=old", "MALFORMED"},
		map[string]string{"OVERRIDE": "new", "ADDED": "x"},
		[]string{"PGPASSWORD", "ABSENT"},
	)
	assert.Equal(t, []string{"KEEP=1", "MALFORMED", "ADDED=x", "OVERRIDE=new"}, env)
	if runtime.GOOS == "windows" {
		assert.Empty(t, EditProcessEnvironment([]string{"Path=x"}, nil, []string{"PATH"}))
	} else {
		assert.Equal(t, []string{"Path=x"}, EditProcessEnvironment([]string{"Path=x"}, nil, []string{"PATH"}))
	}
}

func TestRunPipelineValidation(t *testing.T) {
	t.Parallel()
	runner := NewMockRunner(gomock.NewController(t))
	for _, call := range []*PipelineCall{{}, {Stages: [][]string{{"a"}, {}}}} {
		_, err := RunPipeline(t.Context(), runner, call)
		require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := RunPipeline(ctx, runner, &PipelineCall{Stages: [][]string{{"a"}}})
	require.ErrorIs(t, err, context.Canceled)
	_, err = RunPipeline(t.Context(), runner, &PipelineCall{Stages: [][]string{{"a"}}, StdinFile: filepath.Join(t.TempDir(), "missing")})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
}

func TestRunPipelineOutput(t *testing.T) {
	t.Parallel()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		if spec.Command == "first" {
			_, _ = io.WriteString(spec.Streams.Stdout, "data")
			_, _ = io.WriteString(spec.Streams.Stderr, "warning from first\n")
			return process.Result{Started: true, ExitCode: 2, Err: errUtils.ErrProcessWaitFailed}
		}
		data, _ := io.ReadAll(spec.Streams.Stdin)
		_, _ = spec.Streams.Stdout.Write(data)
		return process.Result{Started: true}
	})
	output, err := RunPipeline(t.Context(), runner, &PipelineCall{Stages: [][]string{{"first"}, {"second", "arg"}}, Check: true})
	require.ErrorIs(t, err, errUtils.ErrPipelineStageFailed)
	require.ErrorIs(t, err, errUtils.ErrScriptProcessFailed)
	assert.Equal(t, "pipeline stages[0] (first) exited with code 2", err.Error())
	assert.Contains(t, strings.Join(cockroach.GetAllDetails(err), "\n"), "warning from first")
	assert.Equal(t, PipelineOutput{Stdout: "data", Stderr: "warning from first\n", ExitCode: 2, ExitCodes: []int{2, 0}}, output)
}

func TestOutputFileRefusesUnusableDestinations(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := openOutputFile(&OutputFile{Path: dir, Mode: 0o600})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
	_, err = openOutputFile(&OutputFile{Path: filepath.Join(dir, "missing", "out"), Mode: 0o600})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links unavailable: %v", err)
	}
	_, err = openOutputFile(&OutputFile{Path: link, Mode: 0o600})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
	assert.Contains(t, err.Error(), "symbolic link")
}

func TestRunProcessStdoutFileAndExpect(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dest := filepath.Join(dir, "out")
	matcher, err := expect.Compile(&schema.Expect{Stderr: []string{"^ready$"}})
	require.NoError(t, err)
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		_, _ = io.WriteString(spec.Streams.Stdout, "file data")
		_, _ = io.WriteString(spec.Streams.Stderr, "starting\n")
		return process.Result{Started: true}
	})
	call := &ProcessCall{Argv: []string{"tool"}, Check: true, StdoutFile: &OutputFile{Path: dest, Mode: 0o600}, Expect: matcher}
	output, err := RunProcess(t.Context(), runner, call)
	require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
	require.ErrorIs(t, err, errUtils.ErrScriptProcessFailed)
	assert.Equal(t, "tool: command output did not match expect", err.Error())
	details := strings.Join(cockroach.GetAllDetails(err), "\n")
	assert.Contains(t, details, "Last lines of stderr from `tool`")
	assert.NotContains(t, details, "Last lines of stdout", "stdout went to the file")
	assert.Empty(t, output.Stdout)
	content, err := os.ReadFile(dest)
	require.NoError(t, err)
	assert.Equal(t, "file data", string(content))

	// The first call ran once without a retry policy. Stdin and stdin_file together are refused.
	_, err = RunProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, Stdin: new(string), StdinFile: dest})
	require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)
	_, err = RunProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, StdinFile: dest})
	require.NoError(t, err, fmt.Sprintf("stdin_file %s must be readable", dest))
}
