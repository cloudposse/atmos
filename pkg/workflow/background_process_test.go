package workflow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/background"
	"github.com/cloudposse/atmos/pkg/schema"
)

// lockedBuffer is a goroutine-safe buffer for live output written by a background step.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// serveCommand runs the test binary as a long-running service that prints "ready" and sleeps.
func serveCommand(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	return fmt.Sprintf("'%s'", filepath.ToSlash(exe))
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestShellRunner_ReadyWaitAndStop(t *testing.T) {
	var out, diag lockedBuffer
	runner := &ShellRunner{Stdout: &out, Stderr: &diag}
	step := &schema.WorkflowStep{
		Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true,
		Command: serveCommand(t), WorkingDirectory: t.TempDir(),
		Ready: &schema.StepReady{Stdout: []string{"^ready$"}},
	}
	handle, err := runner.Start(testCtx(t), step, append(os.Environ(), backgroundServeEnv+"=1"))
	require.NoError(t, err)
	require.NoError(t, handle.WaitReady(testCtx(t)))
	assert.Contains(t, out.String(), "ready")

	started := time.Now()
	require.NoError(t, handle.Stop(testCtx(t)))
	// The helper sleeps for a minute; Stop returns only after its process group was terminated.
	assert.Less(t, time.Since(started), 15*time.Second)
	process := handle.(*shellHandle).ProcessHandle
	assert.False(t, process.Running())
	result, err := process.Wait(testCtx(t))
	require.NoError(t, err)
	assert.True(t, result.Stopped)
	require.NoError(t, handle.Stop(testCtx(t)), "stopping twice is a no-op")
}

func TestShellRunner_ExitBeforeReady(t *testing.T) {
	runner := &ShellRunner{Stdout: &lockedBuffer{}, Stderr: &lockedBuffer{}}
	step := &schema.WorkflowStep{
		Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true,
		Command: "echo starting; exit 3", Ready: &schema.StepReady{Output: []string{"never printed"}},
	}
	handle, err := runner.Start(testCtx(t), step, os.Environ())
	require.NoError(t, err)
	err = handle.WaitReady(testCtx(t))
	require.ErrorIs(t, err, errUtils.ErrBackgroundExited)
	assert.Contains(t, errUtils.Format(err, errUtils.DefaultFormatterConfig()), "code 3")
	require.NoError(t, handle.Stop(testCtx(t)))
}

func TestShellRunner_ReadyTimeoutFromStepTimeout(t *testing.T) {
	runner := &ShellRunner{Stdout: &lockedBuffer{}, Stderr: &lockedBuffer{}}
	step := &schema.WorkflowStep{
		Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true, Timeout: "50ms",
		Command: serveCommand(t), Ready: &schema.StepReady{Output: []string{"never printed"}},
	}
	handle, err := runner.Start(testCtx(t), step, append(os.Environ(), backgroundServeEnv+"=1"))
	require.NoError(t, err)
	require.ErrorIs(t, handle.WaitReady(testCtx(t)), errUtils.ErrBackgroundNotReady)
	// The timeout bounds readiness only; the process keeps running until it is stopped.
	assert.True(t, handle.(*shellHandle).Running())
	require.NoError(t, handle.Stop(testCtx(t)))
}

func TestShellRunner_MasksAndDiscardsOutput(t *testing.T) {
	// Output mode none discards the live output; the kept tail is still available.
	var out lockedBuffer
	runner := &ShellRunner{Stdout: &out, Stderr: &out}
	step := &schema.WorkflowStep{Name: "quiet", Type: schema.TaskTypeShell, Output: "none", Command: "echo hidden"}
	handle, err := runner.Start(testCtx(t), step, os.Environ())
	require.NoError(t, err)
	result, err := handle.(*shellHandle).Wait(testCtx(t))
	require.NoError(t, err)
	assert.Equal(t, "hidden\n", result.Stdout)
	assert.Empty(t, out.String())
}

func TestShellRunner_DryRunStartsNothing(t *testing.T) {
	runner := &ShellRunner{DryRun: true}
	step := &schema.WorkflowStep{Name: "svc", Type: schema.TaskTypeShell, Command: "exit 9", Ready: &schema.StepReady{Output: []string{"x"}}}
	handle, err := runner.Start(testCtx(t), step, nil)
	require.NoError(t, err)
	require.NoError(t, handle.WaitReady(testCtx(t)))
	require.NoError(t, handle.Stop(testCtx(t)))
}

func TestShellRunner_InvalidReadyAndTimeout(t *testing.T) {
	runner := &ShellRunner{}
	_, err := runner.Start(testCtx(t), &schema.WorkflowStep{Name: "svc", Type: "shell", Ready: &schema.StepReady{Output: []string{"("}}}, nil)
	require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
	require.ErrorIs(t, err, schema.ErrWorkflowControlStepInvalid)

	_, err = runner.Start(testCtx(t), &schema.WorkflowStep{Name: "svc", Type: "shell", Timeout: "soon", Ready: &schema.StepReady{Output: []string{"x"}}}, nil)
	require.ErrorIs(t, err, errUtils.ErrStepTimeoutInvalid)
}

func TestBackgroundReadyTimeoutDefault(t *testing.T) {
	timeout, err := backgroundReadyTimeout(&schema.WorkflowStep{})
	require.NoError(t, err)
	assert.Equal(t, readyTimeout, timeout)
	timeout, err = backgroundReadyTimeout(&schema.WorkflowStep{Timeout: "2m"})
	require.NoError(t, err)
	assert.Equal(t, 2*time.Minute, timeout)
}

func TestPrepareBackgroundStep(t *testing.T) {
	step := &schema.WorkflowStep{Name: "svc", Type: "shell", Command: "{{ .raw }}", Timeout: "{{ .t }}"}
	prepared, err := PrepareBackgroundStep(nil, step, "serve --port 8080", "/work", func(raw string) (string, error) {
		assert.Equal(t, "{{ .t }}", raw)
		return "30s", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "serve --port 8080", prepared.Command)
	assert.Equal(t, "/work", prepared.WorkingDirectory)
	assert.Equal(t, "30s", prepared.Timeout)
	assert.Equal(t, "{{ .raw }}", step.Command, "the original step is not modified")

	// Container steps are returned unchanged.
	container := &schema.WorkflowStep{Name: "db", Type: "container"}
	got, err := PrepareBackgroundStep(nil, container, "ignored", "/work", nil)
	require.NoError(t, err)
	assert.Same(t, container, got)

	// A workflow container would wrap the step; the step must opt out.
	def := &schema.WorkflowDefinition{Container: &schema.WorkflowContainer{Image: "alpine"}}
	_, err = PrepareBackgroundStep(def, step, "serve", "/work", nil)
	require.ErrorIs(t, err, schema.ErrWorkflowControlStepInvalid)
	disabled := false
	optOut := &schema.WorkflowStep{Name: "svc", Type: "shell", Container: &schema.WorkflowContainer{Enabled: &disabled}}
	_, err = PrepareBackgroundStep(def, optOut, "serve", "/work", nil)
	require.NoError(t, err)

	_, err = PrepareBackgroundStep(nil, step, "serve", "/work", func(string) (string, error) { return "", assert.AnError })
	require.ErrorIs(t, err, errUtils.ErrStepTimeoutInvalid)
}

func TestShellRunner_WorkflowRegistryLifecycle(t *testing.T) {
	// The workflow orchestration (start, implicit gate, cancel, StopAll) works unchanged with a
	// shell handle behind the dispatcher.
	reg := background.NewRegistry()
	dispatcher := background.NewDispatcher(map[string]background.Runner{
		schema.TaskTypeShell: &ShellRunner{Stdout: &lockedBuffer{}, Stderr: &lockedBuffer{}},
	})
	step := &schema.WorkflowStep{
		Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true, Command: serveCommand(t),
		Ready: &schema.StepReady{Output: []string{"ready"}},
	}
	require.NoError(t, StartBackground(testCtx(t), reg, dispatcher, step, append(os.Environ(), backgroundServeEnv+"=1")))
	gated := map[string]bool{}
	require.NoError(t, GatePendingBackground(testCtx(t), reg, gated))
	assert.True(t, gated["svc"])
	handle, ok := reg.Get("svc")
	require.True(t, ok)
	require.NoError(t, reg.StopAll(testCtx(t)))
	assert.False(t, handle.(*shellHandle).Running())
	assert.Empty(t, reg.Names())
}
