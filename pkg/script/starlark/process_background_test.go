package starlark

import (
	"bytes"
	"context"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

// serviceProbe records what a mocked background process observed.
type serviceProbe struct {
	cancelled atomic.Bool
	started   chan struct{}
	returned  chan struct{}
	startOnce sync.Once
	once      sync.Once
	spec      atomic.Pointer[process.TaskSpec]
}

func newServiceProbe() *serviceProbe {
	return &serviceProbe{started: make(chan struct{}), returned: make(chan struct{})}
}

// serviceRunner returns a runner whose single run prints stdoutText, then blocks until its context
// is cancelled, like kubectl port-forward. A process cancelled before it starts is never run, so
// the run is optional; tests that need it wait for readiness first.
func serviceRunner(t *testing.T, stdoutText string, probe *serviceProbe) *MockRunner {
	t.Helper()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, spec process.TaskSpec) process.Result {
		probe.spec.Store(&spec)
		probe.startOnce.Do(func() { close(probe.started) })
		defer probe.once.Do(func() { close(probe.returned) })
		_, _ = io.WriteString(spec.Streams.Stdout, stdoutText)
		<-ctx.Done()
		probe.cancelled.Store(true)
		return process.Result{Started: true, Canceled: true, ExitCode: -1, Err: ctx.Err()}
	}).MaxTimes(1)
	return runner
}

// exitingRunner returns a runner whose single run prints text to stdout and stderr and exits with code.
func exitingRunner(t *testing.T, stdoutText, stderrText string, code int) *MockRunner {
	t.Helper()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		_, _ = io.WriteString(spec.Streams.Stdout, stdoutText)
		_, _ = io.WriteString(spec.Streams.Stderr, stderrText)
		return process.Result{Started: true, ExitCode: code}
	})
	return runner
}

func TestExecBackgroundWaitReadyAndCancel(t *testing.T) {
	t.Parallel()
	probe := newServiceProbe()
	result, err := runSource(t, `h = exec.run(["kubectl", "port-forward", "svc/api", "8080:80"], background=True, ready="Forwarding from")
same = h.wait_ready(timeout="5s") == h
before = [h.running, h.ready, h.name, h.argv[0], type(h)]
h.cancel()
h.cancel()
output = before + [h.running, same]`, WithProcessRunner(serviceRunner(t, "Forwarding from 127.0.0.1:8080 -> 80\n", probe)))
	require.NoError(t, err)
	assert.JSONEq(t, `[true, true, "kubectl port-forward svc/api 8080:80", "kubectl", "process_handle", false, true]`, result.Value)
	assert.True(t, probe.cancelled.Load(), "cancel() cancels the process context")
	spec := probe.spec.Load()
	require.NotNil(t, spec)
	assert.Equal(t, []string{"port-forward", "svc/api", "8080:80"}, spec.Args)
}

func TestExecBackgroundAutoCancelAtScriptEnd(t *testing.T) {
	t.Parallel()
	probe := newServiceProbe()
	var stdout bytes.Buffer
	_, err := New(WithProcessRunner(serviceRunner(t, "listening\n", probe))).Execute(t.Context(), script.Spec{
		Stdout: &stdout, Stderr: io.Discard,
		Source: `h = exec.run(["server"], background=True, ready={"stdout": ["^listening$"]})
h.wait_ready()
# Deferred calls registered after the start run first, while the process still runs.
defer(lambda: print("running=%s" % h.running))`,
	})
	require.NoError(t, err)
	// Execute returns only after the deferred cancel stopped the process and its run returned.
	select {
	case <-probe.returned:
	default:
		t.Fatal("the background process was still running after the script finished")
	}
	assert.True(t, probe.cancelled.Load())
	assert.Contains(t, stdout.String(), "running=True")
	assert.Contains(t, stdout.String(), "listening\n", "streamed output reaches the script output")
}

func TestExecBackgroundAutoCancelAfterFailure(t *testing.T) {
	t.Parallel()
	probe := newServiceProbe()
	_, err := runSource(t, `h = exec.run(["server"], background=True, ready="up")
h.wait_ready()
fail("boom")`, WithProcessRunner(serviceRunner(t, "up\n", probe)))
	require.ErrorIs(t, err, errUtils.ErrScriptRaised)
	select {
	case <-probe.returned:
	default:
		t.Fatal("a failing script must still stop its background process")
	}
}

func TestExecBackgroundWaitAppliesCheck(t *testing.T) {
	t.Parallel()
	result, err := runSource(t, `r = exec.run(["job"], background=True, output="capture").wait()
output = [r.exit_code, r.stdout, r.stderr]`, WithProcessRunner(exitingRunner(t, "done\n", "note\n", 0)))
	require.NoError(t, err)
	assert.JSONEq(t, `[0, "done\n", "note\n"]`, result.Value)

	_, err = runSource(t, `exec.run(["job"], background=True, output="capture").wait()`, WithProcessRunner(exitingRunner(t, "", "kaput\n", 3)))
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed)
	assert.Contains(t, err.Error(), "job exited with code 3")

	result, err = runSource(t, `output = exec.run(["job"], background=True, check=False).wait().exit_code`, WithProcessRunner(exitingRunner(t, "", "", 3)))
	require.NoError(t, err)
	assert.Equal(t, "3", result.Value)
}

func TestExecBackgroundWaitAfterCancelIsNotChecked(t *testing.T) {
	t.Parallel()
	result, err := runSource(t, `h = exec.run(["server"], background=True, output="capture", ready="up")
h.wait_ready()
h.cancel()
r = h.wait()
output = r.stdout`, WithProcessRunner(serviceRunner(t, "up\n", newServiceProbe())))
	require.NoError(t, err)
	assert.Equal(t, "up\n", result.Value)
}

func TestExecBackgroundExitedBeforeReady(t *testing.T) {
	t.Parallel()
	_, err := runSource(t, `exec.run(["kubectl", "port-forward"], background=True, ready="Forwarding from").wait_ready()`,
		WithProcessRunner(exitingRunner(t, "", "error: unable to listen on port 8080\n", 1)))
	require.ErrorIs(t, err, errUtils.ErrBackgroundExited)
	assert.Contains(t, err.Error(), "exited with code 1 before it was ready")
}

func TestExecBackgroundStartFailure(t *testing.T) {
	t.Parallel()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Return(process.Result{ExitCode: -1, Err: errUtils.ErrProcessStartFailed})
	_, err := runSource(t, `exec.run(["missing"], background=True, ready="up").wait_ready()`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrBackgroundStartFailed)

	runner = NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Return(process.Result{ExitCode: -1, Err: errUtils.ErrProcessStartFailed})
	_, err = runSource(t, `exec.run(["missing"], background=True, check=False).wait()`, WithProcessRunner(runner))
	require.ErrorIs(t, err, errUtils.ErrStarlarkProcessFailed, "a process that cannot start fails wait() even with check=False")
}

func TestExecBackgroundWaitReadyTimeout(t *testing.T) {
	t.Parallel()
	probe := newServiceProbe()
	// The readiness pattern never matches. The generous timeout gives the worker time to enter the
	// mocked run; teardown can still cancel a worker that has not started, which the mock allows.
	_, err := runSource(t, `exec.run(["server"], background=True, ready="never printed").wait_ready(timeout="100ms")`,
		WithProcessRunner(serviceRunner(t, "booting\n", probe)))
	require.ErrorIs(t, err, errUtils.ErrBackgroundNotReady)
	assert.Contains(t, err.Error(), "did not become ready")
	select {
	case <-probe.started:
		// The process is still cancelled at script end, which unblocks the mocked run.
		select {
		case <-probe.returned:
		case <-time.After(5 * time.Second):
			t.Fatal("the started process was not stopped at script end")
		}
		assert.True(t, probe.cancelled.Load())
	default:
		t.Log("the worker was cancelled before the mocked run started; nothing to assert on cancellation")
	}
}

func TestExecBackgroundReadyForms(t *testing.T) {
	t.Parallel()
	for _, ready := range []string{`"^ready$"`, `{"output": "ready"}`, `{"stdout": ["nope", "/^ready$/"]}`} {
		_, err := runSource(t, `exec.run(["server"], background=True, ready=`+ready+`).wait_ready(timeout="5s")`,
			WithProcessRunner(serviceRunner(t, "boot\nready\n", newServiceProbe())))
		require.NoError(t, err, ready)
	}
}

func TestExecBackgroundInvalidArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, want string }{
		{`exec.run(["x"], ready="up")`, "ready requires background=True"},
		{`exec.run(["x"], background=True, timeout="5s")`, "timeout cannot be combined with background=True"},
		{`exec.run(["x"], background=True, retry={"max_attempts": 2})`, "retry cannot be combined with background=True"},
		{`exec.run(["x"], background=True, expect={"output": ["up"]})`, "expect cannot be combined with background=True"},
		{`exec.run(["x"], background=True, output="viewport")`, `output="viewport" cannot be combined`},
		{`exec.run(["x"], background=True, ready=1)`, "ready must be a string or a dictionary"},
		{`exec.run(["x"], background=True, ready={"status": [200]})`, `unknown ready field "status"`},
		{`exec.run(["x"], background=True, ready={"stdout": [1]})`, "ready.stdout[0] must be a string"},
		{`exec.run(["x"], background=True, ready={})`, "ready must list at least one pattern"},
		{`exec.run(["x"], background=True, ready="(")`, "invalid ready"},
		{`exec.run(["x"], background=True, ready="up", stdout_file="out.txt")`, "cannot be combined with stdout_file"},
	} {
		_, err := runSource(t, tc.source, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
		require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument, tc.source)
		assert.Contains(t, err.Error(), tc.want, tc.source)
	}
}

func TestExecBackgroundStderrReadyWithStdoutFile(t *testing.T) {
	t.Parallel()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, spec process.TaskSpec) process.Result {
		_, _ = io.WriteString(spec.Streams.Stdout, "payload")
		_, _ = io.WriteString(spec.Streams.Stderr, "listening\n")
		<-ctx.Done()
		return process.Result{Started: true, Canceled: true, ExitCode: -1}
	})
	dir := t.TempDir()
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		WorkingDirectory: dir, Stdout: io.Discard, Stderr: io.Discard,
		Source: `h = exec.run(["server"], background=True, stdout_file="out.txt", ready={"stderr": "listening"})
h.wait_ready(timeout="5s")`,
	})
	require.NoError(t, err)
}

func TestExecBackgroundWaitReadyRejectsBadTimeout(t *testing.T) {
	t.Parallel()
	_, err := runSource(t, `exec.run(["server"], background=True).wait_ready(timeout="soon")`,
		WithProcessRunner(serviceRunner(t, "", newServiceProbe())))
	require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
	assert.Contains(t, err.Error(), "timeout must be a positive duration")
}

func TestExecBackgroundHandleIsUnhashableAndListsAttrs(t *testing.T) {
	t.Parallel()
	result, err := runSource(t, `h = exec.run(["server"], background=True)
output = dir(h)`, WithProcessRunner(serviceRunner(t, "", newServiceProbe())))
	require.NoError(t, err)
	assert.JSONEq(t, `["argv", "cancel", "name", "ready", "running", "wait", "wait_ready"]`, result.Value)

	_, err = runSource(t, `h = exec.run(["server"], background=True)
d = {h: 1}`, WithProcessRunner(serviceRunner(t, "", newServiceProbe())))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unhashable")
}

func TestExecBackgroundInterruptStopsTheProcess(t *testing.T) {
	// Not parallel: the interrupt harness swaps package-level hooks.
	h := installInterruptHarness(t)
	probe := newServiceProbe()
	started := make(chan struct{})
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(ctx context.Context, spec process.TaskSpec) process.Result {
		if spec.Command == "block" {
			close(started)
			<-ctx.Done()
			return process.Result{Err: ctx.Err()}
		}
		defer probe.once.Do(func() { close(probe.returned) })
		_, _ = io.WriteString(spec.Streams.Stdout, "ready\n")
		<-ctx.Done()
		probe.cancelled.Store(true)
		return process.Result{Started: true, Canceled: true, ExitCode: -1}
	})
	go func() {
		<-started
		h.deliver <- os.Interrupt
	}()
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{Name: "test.star", Stdout: io.Discard, Stderr: io.Discard, Source: `
exec.run(["server"], background=True, ready="ready").wait_ready()
exec.run(["block"])
`})
	require.ErrorIs(t, err, errUtils.ErrScriptInterrupted)
	select {
	case <-probe.returned:
	default:
		t.Fatal("an interrupted script must stop its background process before it returns")
	}
}
