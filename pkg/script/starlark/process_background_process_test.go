package starlark

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/script"
)

// runBackgroundScript runs source with real processes, with the helper mode enabled.
func runBackgroundScript(t *testing.T, source string) (script.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	return New().Execute(ctx, script.Spec{
		WorkingDirectory: t.TempDir(), Stdout: io.Discard, Stderr: io.Discard,
		Source: fmt.Sprintf("helper_env = {%q: \"1\"}\n", helperProcessEnv) + source,
	})
}

func TestExecBackgroundRealProcessCancelReapsPromptly(t *testing.T) {
	t.Parallel()
	started := time.Now()
	result, err := runBackgroundScript(t, fmt.Sprintf(`h = exec.run(%s, env=helper_env, background=True, ready="^Forwarding from")
h.wait_ready(timeout="30s")
running = h.running
h.cancel()
output = [running, h.running, h.wait().stdout]`, helperStage(t, "serve", "Forwarding from 127.0.0.1:8080")))
	require.NoError(t, err)
	assert.JSONEq(t, `[true, false, "Forwarding from 127.0.0.1:8080\n"]`, result.Value)
	// The helper sleeps for a minute; cancel() returns once its process group was terminated.
	assert.Less(t, time.Since(started), 30*time.Second)
}

func TestExecBackgroundRealProcessAutoCancel(t *testing.T) {
	t.Parallel()
	started := time.Now()
	_, err := runBackgroundScript(t, fmt.Sprintf(`exec.run(%s, env=helper_env, background=True, ready="ready").wait_ready()`,
		helperStage(t, "serve", "ready")))
	require.NoError(t, err)
	assert.Less(t, time.Since(started), 30*time.Second, "the script ends promptly because its deferred cancel stops the helper")
}

func TestExecBackgroundCancelStopsOnlyTheStartedProcess(t *testing.T) {
	t.Parallel()
	// An unrelated process, such as a listener that was already running, must survive cancel().
	exe, err := os.Executable()
	require.NoError(t, err)
	unrelated := exec.Command(exe, "sleep")
	unrelated.Env = append(os.Environ(), helperProcessEnv+"=1")
	require.NoError(t, unrelated.Start())
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = unrelated.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = unrelated.Process.Kill()
		<-exited
	})

	_, err = runBackgroundScript(t, fmt.Sprintf(`h = exec.run(%s, env=helper_env, background=True, ready="ready")
h.wait_ready(timeout="30s")
h.cancel()`, helperStage(t, "serve", "ready")))
	require.NoError(t, err)

	select {
	case <-exited:
		t.Fatalf("cancel() stopped an unrelated process: %v", waitErr)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestExecBackgroundRealProcessExitBeforeReady(t *testing.T) {
	t.Parallel()
	_, err := runBackgroundScript(t, fmt.Sprintf(`exec.run(%s, env=helper_env, background=True, ready="never").wait_ready(timeout="30s")`,
		helperStage(t, "exit", "4", "port in use")))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited with code 4 before it was ready")
}
