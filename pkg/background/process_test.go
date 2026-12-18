package background

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/schema"
)

// testWait bounds every blocking call in these tests so a bug fails instead of hanging.
const testWait = 5 * time.Second

// serviceRun returns a run function that writes lines to stdout and stderr, then blocks until its
// context is cancelled, like a port-forward or a local server. The cancelled flag records the cancellation.
func serviceRun(stdoutText, stderrText string, cancelled *atomic.Bool) ProcessRunFunc {
	return func(ctx context.Context, stdout, stderr io.Writer) ProcessExit {
		_, _ = io.WriteString(stdout, stdoutText)
		_, _ = io.WriteString(stderr, stderrText)
		<-ctx.Done()
		if cancelled != nil {
			cancelled.Store(true)
		}
		return ProcessExit{ExitCode: -1, Err: ctx.Err()}
	}
}

func outputMatcher(t *testing.T, e *schema.Expect) *expect.Matcher {
	t.Helper()
	m, err := expect.Compile(e)
	require.NoError(t, err)
	require.NotNil(t, m)
	return m
}

func waitCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testWait)
	t.Cleanup(cancel)
	return ctx
}

func TestStartProcess_ReadyByPattern(t *testing.T) {
	cases := []struct {
		name   string
		expect *schema.Expect
		stdout string
		stderr string
	}{
		{"stdout", &schema.Expect{Stdout: []string{"^Forwarding from"}}, "Forwarding from 127.0.0.1:8080\n", ""},
		{"stderr", &schema.Expect{Stderr: []string{"listening"}}, "", "server listening\n"},
		{"combined output matches stderr", &schema.Expect{Output: []string{"/^ready$/"}}, "starting\n", "ready\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := StartProcess(context.Background(), &ProcessSpec{
				Name: "svc", Run: serviceRun(tc.stdout, tc.stderr, nil), Ready: outputMatcher(t, tc.expect),
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = h.Stop(context.Background()) })
			require.NoError(t, h.WaitReady(waitCtx(t)))
			assert.True(t, h.IsReady())
			assert.True(t, h.Running())
		})
	}
}

func TestStartProcess_PatternAnchorsAtLines(t *testing.T) {
	// The pattern is multiline: ^ anchors at the start of any line, so a later line matches.
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "svc", Run: serviceRun("boot\nready\n", "", nil), Ready: outputMatcher(t, &schema.Expect{Output: []string{"^ready$"}}),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Stop(context.Background()) })
	require.NoError(t, h.WaitReady(waitCtx(t)))
}

func TestStartProcess_ReadyWithoutCheck(t *testing.T) {
	block := make(chan struct{})
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc", Run: func(ctx context.Context, _, _ io.Writer) ProcessExit {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return ProcessExit{}
	}})
	require.NoError(t, err)
	t.Cleanup(func() { close(block); _ = h.Stop(context.Background()) })
	// Ready immediately, before the process printed anything.
	assert.True(t, h.IsReady())
	require.NoError(t, h.WaitReady(context.Background()))
}

func TestStartProcess_ExitBeforeReady(t *testing.T) {
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "svc",
		Run: func(_ context.Context, stdout, _ io.Writer) ProcessExit {
			_, _ = io.WriteString(stdout, "bind: address already in use\n")
			return ProcessExit{ExitCode: 3, Err: errors.New("exit status 3")}
		},
		Ready: outputMatcher(t, &schema.Expect{Output: []string{"Forwarding from"}}),
	})
	require.NoError(t, err)
	err = h.WaitReady(waitCtx(t))
	require.ErrorIs(t, err, errUtils.ErrBackgroundExited)
	assert.Contains(t, strings.Join(errUtils.AllDetails(err), "\n"), "exited with code 3")

	result, waitErr := h.Wait(waitCtx(t))
	require.NoError(t, waitErr)
	assert.Equal(t, 3, result.ExitCode)
	assert.Equal(t, "bind: address already in use\n", result.Stdout)
	assert.False(t, result.Stopped)
	assert.False(t, h.Running())
}

func TestStartProcess_ReadyJustBeforeExitIsReady(t *testing.T) {
	// A process that prints its readiness line and then exits was ready; the exit is not a failure
	// of the readiness wait.
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "job",
		Run: func(_ context.Context, stdout, _ io.Writer) ProcessExit {
			_, _ = io.WriteString(stdout, "done\n")
			return ProcessExit{}
		},
		Ready: outputMatcher(t, &schema.Expect{Stdout: []string{"done"}}),
	})
	require.NoError(t, err)
	<-h.Done()
	require.NoError(t, h.WaitReady(waitCtx(t)))
}

func TestStartProcess_WaitReadyTimeout(t *testing.T) {
	var cancelled atomic.Bool
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "svc", Run: serviceRun("starting\n", "", &cancelled),
		Ready: outputMatcher(t, &schema.Expect{Output: []string{"never"}}), ReadyTimeout: 20 * time.Millisecond,
	})
	require.NoError(t, err)
	err = h.WaitReady(context.Background())
	require.ErrorIs(t, err, errUtils.ErrBackgroundNotReady)
	// A readiness timeout does not stop the process.
	assert.True(t, h.Running())
	assert.False(t, cancelled.Load())

	// The caller's deadline bounds the wait as well.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	h2, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc2", Run: serviceRun("", "", nil), Ready: outputMatcher(t, &schema.Expect{Output: []string{"never"}})})
	require.NoError(t, err)
	require.ErrorIs(t, h2.WaitReady(ctx), errUtils.ErrBackgroundNotReady)

	// A cancelled context (not a deadline) returns its own error.
	cancelled2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	require.ErrorIs(t, h2.WaitReady(cancelled2), context.Canceled)

	require.NoError(t, h.Stop(context.Background()))
	require.NoError(t, h2.Stop(context.Background()))
	assert.True(t, cancelled.Load())
}

func TestStartProcess_StopReapsAndIsIdempotent(t *testing.T) {
	var cancelled atomic.Bool
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc", Run: serviceRun("up\n", "", &cancelled)})
	require.NoError(t, err)
	require.True(t, h.Running())

	require.NoError(t, h.Stop(waitCtx(t)))
	// Stop returns only after the run function returned.
	assert.True(t, cancelled.Load())
	assert.False(t, h.Running())
	require.NoError(t, h.Stop(waitCtx(t)), "a second Stop is a no-op")

	result, err := h.Wait(waitCtx(t))
	require.NoError(t, err)
	assert.True(t, result.Stopped)
	assert.Equal(t, "up\n", result.Stdout)
}

func TestStartProcess_StopAfterExitIsNotStopped(t *testing.T) {
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "job", Run: func(context.Context, io.Writer, io.Writer) ProcessExit {
		return ProcessExit{ExitCode: 0}
	}})
	require.NoError(t, err)
	<-h.Done()
	require.NoError(t, h.Stop(context.Background()))
	result, err := h.Wait(context.Background())
	require.NoError(t, err)
	assert.False(t, result.Stopped, "a process that exited on its own was not stopped")
}

func TestStartProcess_StopWithDoneContextStillReaps(t *testing.T) {
	var cancelled atomic.Bool
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc", Run: serviceRun("", "", &cancelled)})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, h.Stop(ctx))
	assert.True(t, cancelled.Load())
}

func TestStartProcess_StopFailsWhenProcessIgnoresCancellation(t *testing.T) {
	release := make(chan struct{})
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "stuck", Run: func(context.Context, io.Writer, io.Writer) ProcessExit {
		<-release
		return ProcessExit{}
	}})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, h.Stop(ctx), errUtils.ErrBackgroundStopFailed)
	close(release)
	require.NoError(t, h.Stop(waitCtx(t)))
}

func TestStartProcess_ParentContextStopsProcess(t *testing.T) {
	var cancelled atomic.Bool
	parent, cancel := context.WithCancel(context.Background())
	h, err := StartProcess(parent, &ProcessSpec{Name: "svc", Run: serviceRun("", "", &cancelled)})
	require.NoError(t, err)
	cancel()
	select {
	case <-h.Done():
	case <-time.After(testWait):
		t.Fatal("process did not stop when its parent context was cancelled")
	}
	assert.True(t, cancelled.Load())
}

func TestStartProcess_WaitHonorsContext(t *testing.T) {
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc", Run: serviceRun("", "", nil)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Stop(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = h.Wait(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestStartProcess_ForwardsLiveOutput(t *testing.T) {
	var out, diag bytes.Buffer
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "svc", Run: serviceRun("hello\n", "warn\n", nil), Stdout: &out, Stderr: &diag,
		Ready: outputMatcher(t, &schema.Expect{Stderr: []string{"warn"}}),
	})
	require.NoError(t, err)
	require.NoError(t, h.WaitReady(waitCtx(t)))
	require.NoError(t, h.Stop(waitCtx(t)))
	assert.Equal(t, "hello\n", out.String())
	assert.Equal(t, "warn\n", diag.String())
}

type gatedWriter struct {
	started chan struct{}
	release chan struct{}
}

func (w *gatedWriter) Write(p []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(p), nil
}

func TestStartProcess_ReadyAfterForwarding(t *testing.T) {
	out := &gatedWriter{started: make(chan struct{}), release: make(chan struct{})}
	ctx := waitCtx(t)
	h, err := StartProcess(ctx, &ProcessSpec{
		Name: "svc", Run: serviceRun("ready\n", "", nil), Stdout: out,
		Ready: outputMatcher(t, &schema.Expect{Stdout: []string{"^ready$"}}),
	})
	require.NoError(t, err)
	defer func() { _ = h.Stop(ctx) }()
	release := sync.OnceFunc(func() { close(out.release) })
	defer release()

	select {
	case <-out.started:
		assert.False(t, h.IsReady(), "the matching line is still being forwarded")
	case <-ctx.Done():
		t.Fatal("live writer never received the readiness line")
	}
	release()
	require.NoError(t, h.WaitReady(ctx))
}

func TestStartProcess_BoundedOutput(t *testing.T) {
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "chatty", OutputLimit: 8,
		Run: func(_ context.Context, stdout, _ io.Writer) ProcessExit {
			for i := 0; i < 100; i++ {
				_, _ = io.WriteString(stdout, "0123456789")
			}
			_, _ = io.WriteString(stdout, "TAIL")
			return ProcessExit{}
		},
	})
	require.NoError(t, err)
	result, err := h.Wait(waitCtx(t))
	require.NoError(t, err)
	assert.Equal(t, "6789TAIL", result.Stdout)
}

func TestStartProcess_ConcurrentWrites(t *testing.T) {
	// Both streams are written from separate goroutines, as os/exec copies each pipe; -race checks
	// the handle's locking, and the readiness line written last must still be found.
	var forwarded bytes.Buffer
	h, err := StartProcess(context.Background(), &ProcessSpec{
		Name: "svc", Stdout: &forwarded, Stderr: &forwarded,
		Ready: outputMatcher(t, &schema.Expect{Output: []string{"^READY$"}}),
		Run: func(ctx context.Context, stdout, stderr io.Writer) ProcessExit {
			var wg sync.WaitGroup
			for _, w := range []io.Writer{stdout, stderr} {
				wg.Add(1)
				go func(w io.Writer) {
					defer wg.Done()
					for i := 0; i < 200; i++ {
						_, _ = io.WriteString(w, "line\n")
					}
				}(w)
			}
			wg.Wait()
			_, _ = io.WriteString(stdout, "READY\n")
			<-ctx.Done()
			return ProcessExit{ExitCode: -1}
		},
	})
	require.NoError(t, err)
	require.NoError(t, h.WaitReady(waitCtx(t)))
	require.NoError(t, h.Stop(waitCtx(t)))
	result, err := h.Wait(waitCtx(t))
	require.NoError(t, err)
	assert.Equal(t, 201, strings.Count(result.Stdout, "\n"))
	assert.Equal(t, 200, strings.Count(result.Stderr, "\n"))
	assert.Equal(t, 401, strings.Count(forwarded.String(), "\n"))
}

func TestStartProcess_PanicIsReported(t *testing.T) {
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "boom", Run: func(context.Context, io.Writer, io.Writer) ProcessExit {
		panic("boom")
	}})
	require.NoError(t, err)
	result, err := h.Wait(waitCtx(t))
	require.NoError(t, err)
	require.ErrorIs(t, result.Err, errUtils.ErrBackgroundStartFailed)
	assert.Equal(t, -1, result.ExitCode)
}

func TestStartProcess_RequiresRun(t *testing.T) {
	_, err := StartProcess(context.Background(), &ProcessSpec{Name: "x"})
	require.ErrorIs(t, err, errUtils.ErrBackgroundInvalid)
	_, err = StartProcess(context.Background(), nil)
	require.ErrorIs(t, err, errUtils.ErrBackgroundInvalid)
}

func TestProcessHandle_RegistryStopAll(t *testing.T) {
	var cancelled atomic.Bool
	h, err := StartProcess(context.Background(), &ProcessSpec{Name: "svc", Run: serviceRun("", "", &cancelled)})
	require.NoError(t, err)
	reg := NewRegistry()
	reg.Register(h)
	require.NoError(t, reg.StopAll(context.Background()))
	assert.True(t, cancelled.Load())
	assert.Equal(t, "svc", h.Name())
}

func TestTailBuffer(t *testing.T) {
	b := tailBuffer{limit: 4}
	b.write([]byte("ab"))
	assert.Equal(t, "ab", b.String())
	b.write([]byte("cdef"))
	assert.Equal(t, "cdef", b.String())
	b.write([]byte("0123456789"))
	assert.Equal(t, "6789", b.String())
	assert.Equal(t, int64(12), b.dropped)
	for _, c := range "xyz" {
		b.write([]byte(string(c)))
	}
	assert.Equal(t, "9xyz", b.String())
}
