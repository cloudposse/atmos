package script

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
)

func TestRunStreamingProcessWritesOnlyToTheCallWriters(t *testing.T) {
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		input, _ := io.ReadAll(spec.Streams.Stdin)
		_, _ = io.WriteString(spec.Streams.Stdout, "out:"+string(input))
		_, _ = io.WriteString(spec.Streams.Stderr, "err")
		assert.Equal(t, "tool", spec.Command)
		assert.Equal(t, []string{"--serve"}, spec.Args)
		return process.Result{Started: true}
	})
	var stdout, stderr bytes.Buffer
	input := "hello"
	result, err := RunStreamingProcess(t.Context(), runner, &ProcessCall{
		Argv: []string{"tool", "--serve"}, Stdin: &input, Stdout: &stdout, Stderr: &stderr,
	})
	require.NoError(t, err)
	assert.True(t, result.Started)
	assert.Equal(t, "out:hello", stdout.String())
	assert.Equal(t, "err", stderr.String())
}

func TestRunStreamingProcessStdoutFile(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out.txt")
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		_, isFile := spec.Streams.Stdout.(*os.File)
		assert.True(t, isFile)
		_, _ = io.WriteString(spec.Streams.Stdout, "payload")
		return process.Result{Started: true}
	})
	var stdout bytes.Buffer
	_, err := RunStreamingProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, Stdout: &stdout, StdoutFile: &OutputFile{Path: dest, Mode: 0o600}})
	require.NoError(t, err)
	content, err := os.ReadFile(dest)
	require.NoError(t, err)
	assert.Equal(t, "payload", string(content))
	assert.Empty(t, stdout.String())
}

func TestRunStreamingProcessRejectsUnrunnableCalls(t *testing.T) {
	runner := NewMockRunner(gomock.NewController(t))
	_, err := RunStreamingProcess(t.Context(), runner, &ProcessCall{})
	require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)

	input := "x"
	_, err = RunStreamingProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, Stdin: &input, StdinFile: "in.txt"})
	require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = RunStreamingProcess(ctx, runner, &ProcessCall{Argv: []string{"tool"}})
	require.ErrorIs(t, err, context.Canceled)

	_, err = RunStreamingProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, StdinFile: filepath.Join(t.TempDir(), "missing")})
	require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
}

func TestStreamingProcessErrorAppliesCheck(t *testing.T) {
	call := &ProcessCall{Argv: []string{"server"}, Check: true}
	output := &ProcessOutput{Stderr: "bind: address already in use\n"}

	require.NoError(t, StreamingProcessError(call, &process.Result{Started: true}, output))

	err := StreamingProcessError(call, &process.Result{Started: true, ExitCode: 3}, output)
	require.ErrorIs(t, err, errUtils.ErrScriptProcessFailed)
	assert.Contains(t, err.Error(), "server exited with code 3")

	unchecked := &ProcessCall{Argv: []string{"server"}}
	require.NoError(t, StreamingProcessError(unchecked, &process.Result{Started: true, ExitCode: 3}, output))

	// A process that never started fails regardless of check.
	err = StreamingProcessError(unchecked, &process.Result{ExitCode: -1, Err: errUtils.ErrProcessStartFailed}, output)
	require.ErrorIs(t, err, errUtils.ErrScriptProcessFailed)
	assert.Contains(t, err.Error(), "failed to start server")
}

func TestRunStreamingProcessRefusesTerminalStdin(t *testing.T) {
	orig := backgroundStdinIsTerminal
	t.Cleanup(func() { backgroundStdinIsTerminal = orig })
	var checked io.Reader
	backgroundStdinIsTerminal = func(stdin io.Reader) bool {
		checked = stdin
		return true
	}
	input := filepath.Join(t.TempDir(), "tty")
	require.NoError(t, os.WriteFile(input, nil, 0o600))

	// The runner is never called: a terminal stdin is refused before the process starts.
	runner := NewMockRunner(gomock.NewController(t))
	result, err := RunStreamingProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, StdinFile: input})
	require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)
	assert.Contains(t, err.Error(), "terminal")
	assert.Equal(t, -1, result.ExitCode)
	file, ok := checked.(*os.File)
	require.True(t, ok, "the opened stdin_file is what is checked")
	assert.Equal(t, input, file.Name())
}

func TestRunStreamingProcessTerminalStdinKeepsStdoutFile(t *testing.T) {
	orig := backgroundStdinIsTerminal
	t.Cleanup(func() { backgroundStdinIsTerminal = orig })
	backgroundStdinIsTerminal = func(io.Reader) bool { return true }
	dir := t.TempDir()
	input := filepath.Join(dir, "tty")
	require.NoError(t, os.WriteFile(input, nil, 0o600))
	dest := filepath.Join(dir, "out.txt")
	require.NoError(t, os.WriteFile(dest, []byte("earlier run"), 0o600))

	// A refused terminal stdin must not truncate the stdout_file of an earlier run.
	runner := NewMockRunner(gomock.NewController(t))
	_, err := RunStreamingProcess(t.Context(), runner, &ProcessCall{
		Argv: []string{"tool"}, StdinFile: input, StdoutFile: &OutputFile{Path: dest, Mode: 0o600},
	})
	require.ErrorIs(t, err, errUtils.ErrScriptInvalidArgument)
	content, readErr := os.ReadFile(dest)
	require.NoError(t, readErr)
	assert.Equal(t, "earlier run", string(content))
}

func TestBackgroundStdinIsTerminalRejectsNonFiles(t *testing.T) {
	assert.False(t, backgroundStdinIsTerminal(nil))
	assert.False(t, backgroundStdinIsTerminal(bytes.NewBufferString("x")))
	file, err := os.Open(os.DevNull)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	assert.False(t, backgroundStdinIsTerminal(file), "a character device that is not a terminal is accepted")
}
