package starlark

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

// helperStage returns a Starlark argv list that runs the test binary in a helper mode.
func helperStage(t *testing.T, args ...string) string {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	quoted := []string{fmt.Sprintf("%q", executable)}
	for _, arg := range args {
		quoted = append(quoted, fmt.Sprintf("%q", arg))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// runPipeline runs an exec.pipeline call with real processes in dir.
func runPipeline(t *testing.T, dir, stages, kwargs string) (script.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	return New().Execute(ctx, script.Spec{
		WorkingDirectory: dir,
		Source: fmt.Sprintf(`r = exec.pipeline([%s], env={%q: "1"}, output="capture"%s)
output = {"stdout": r.stdout, "code": r.exit_code, "codes": r.exit_codes}`, stages, helperProcessEnv, kwargs),
	})
}

func TestPipelineProcessesWriteFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stages := strings.Join([]string{helperStage(t, "emit", "1000"), helperStage(t, "upper"), helperStage(t, "cat")}, ", ")
	result, err := runPipeline(t, dir, stages, `, stdout_file="out.txt"`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"stdout": "", "code": 0, "codes": [0, 0, 0]}`, result.Value)
	content, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("A", 1000), string(content))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "out.txt"))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestPipelineProcessesStreamLargeData(t *testing.T) {
	t.Parallel()
	const size = 64 << 20
	dir := t.TempDir()
	// Into a file: the data flows from process to process and to the file.
	stages := strings.Join([]string{helperStage(t, "emit", fmt.Sprint(size)), helperStage(t, "upper")}, ", ")
	_, err := runPipeline(t, dir, stages, `, stdout_file="large.bin"`)
	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(dir, "large.bin"))
	require.NoError(t, err)
	assert.Equal(t, int64(size), info.Size())

	// Into a counting stage: only its small result is captured.
	stages = strings.Join([]string{helperStage(t, "emit", fmt.Sprint(size)), helperStage(t, "cat"), helperStage(t, "count")}, ", ")
	result, err := runPipeline(t, dir, stages, "")
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"stdout": "%d", "code": 0, "codes": [0, 0, 0]}`, size), result.Value)
}

func TestPipelineProcessesStdinFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in.txt"), []byte("hello pipeline"), 0o600))
	result, err := runPipeline(t, dir, helperStage(t, "upper"), `, stdin_file="in.txt"`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"stdout": "HELLO PIPELINE", "code": 0, "codes": [0]}`, result.Value)
}

func TestPipelineProcessesPipefail(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stages := strings.Join([]string{helperStage(t, "exit", "0"), helperStage(t, "exit", "4", "failed"), helperStage(t, "cat")}, ", ")
	result, err := runPipeline(t, dir, stages, `, check=False`)
	require.NoError(t, err)
	assert.JSONEq(t, `{"stdout": "", "code": 4, "codes": [0, 4, 0]}`, result.Value)

	_, err = runPipeline(t, dir, stages, "")
	require.ErrorIs(t, err, errUtils.ErrPipelineStageFailed)
	assert.Contains(t, err.Error(), "stages[1]")
	assert.Contains(t, err.Error(), "exited with code 4")
	assert.Contains(t, errUtils.Format(err, errUtils.DefaultFormatterConfig()), "failed")
}

func TestPipelineProcessesEarlyReaderExit(t *testing.T) {
	t.Parallel()
	// The reader exits without reading; the writer gets EPIPE instead of blocking forever.
	stages := strings.Join([]string{helperStage(t, "emit", fmt.Sprint(1<<30)), helperStage(t, "exit", "0")}, ", ")
	result, err := runPipeline(t, t.TempDir(), stages, `, check=False`)
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"stdout": "", "code": %d, "codes": [%d, 0]}`, helperWriteFailed, helperWriteFailed), result.Value)
}

func TestPipelineProcessesTimeoutKillsEveryStage(t *testing.T) {
	t.Parallel()
	stages := strings.Join([]string{helperStage(t, "emit", "10"), helperStage(t, "sleep"), helperStage(t, "cat")}, ", ")
	started := time.Now()
	_, err := runPipeline(t, t.TempDir(), stages, `, timeout="300ms"`)
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	assert.Contains(t, err.Error(), "timed out after 300ms")
	// The sleeping stage would run for a minute; returning means every stage was stopped and reaped.
	assert.Less(t, time.Since(started), 30*time.Second)
}

func TestPipelineProcessesScriptCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := New().Execute(ctx, script.Spec{
		Source: fmt.Sprintf(`exec.pipeline([%s, %s], env={%q: "1"})`, helperStage(t, "sleep"), helperStage(t, "cat"), helperProcessEnv),
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 30*time.Second)
}
