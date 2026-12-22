package background

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/perf"
)

// stopGracePeriod bounds how long Stop waits for the process to exit when the caller's context is
// already done, so teardown at the end of a cancelled run still reaps what it started.
const stopGracePeriod = 10 * time.Second

// ProcessExit is what a ProcessRunFunc reports when the process ends.
type ProcessExit struct {
	// ExitCode is the process's exit code.
	ExitCode int
	// Err describes a failure to start, a non-zero exit, or a cancellation. It is nil for a clean exit.
	Err error
}

// ProcessRunFunc runs the supervised process and blocks until it exits. It must write the
// process's output to stdout and stderr, and it must end the process, and every process the
// process started, when ctx is cancelled. The pkg/process DefaultRunner and RunShellInterpreter
// both do that by terminating the child's process group, so cancelling never signals an unrelated
// process by PID, name, or port.
type ProcessRunFunc func(ctx context.Context, stdout, stderr io.Writer) ProcessExit

// ProcessSpec describes a process for StartProcess to supervise.
type ProcessSpec struct {
	// Name identifies the process, for example the workflow step name.
	Name string
	// Run runs the process. It is called once, on its own goroutine.
	Run ProcessRunFunc
	// Stdout and Stderr receive the process's output live. Nil discards it; it is still kept for
	// readiness and the result. Writes are serialized, so one writer may serve both streams.
	Stdout, Stderr io.Writer
	// Ready is the readiness check: the process is ready the first time its accumulated output
	// matches. Nil means the process is ready as soon as it has started.
	Ready *expect.Matcher
	// ReadyTimeout bounds WaitReady in addition to the caller's context. Zero means no bound.
	ReadyTimeout time.Duration
	// OutputLimit is the number of bytes kept per stream; DefaultOutputLimit when zero.
	OutputLimit int
}

// ProcessResult is the outcome of a supervised process.
type ProcessResult struct {
	// ExitCode and Err are what the process's ProcessRunFunc reported.
	ExitCode int
	Err      error
	// Stdout and Stderr are the last OutputLimit bytes of each stream.
	Stdout, Stderr string
	// Stopped reports that Stop ended the process; false means it exited on its own.
	Stopped bool
}

// ProcessHandle supervises one process started by StartProcess. It implements Handle and is safe
// for concurrent use.
type ProcessHandle struct {
	name         string
	ready        *expect.Matcher
	readyTimeout time.Duration
	cancel       context.CancelFunc
	done         chan struct{}
	readyCh      chan struct{}
	readyOnce    sync.Once

	mu             sync.Mutex
	stdout, stderr tailBuffer
	stopped        bool
	result         ProcessResult

	forwardMu              sync.Mutex
	forwardOut, forwardErr io.Writer
}

var _ Handle = (*ProcessHandle)(nil)

// StartProcess starts spec.Run on its own goroutine under a context derived from ctx and returns
// a handle that supervises it. Cancelling ctx stops the process as Stop does.
func StartProcess(ctx context.Context, spec *ProcessSpec) (*ProcessHandle, error) {
	defer perf.Track(nil, "background.StartProcess")()

	if spec == nil || spec.Run == nil {
		return nil, errUtils.Build(errUtils.ErrBackgroundInvalid).
			WithExplanation("A background process needs a command to run.").
			Err()
	}
	limit := spec.OutputLimit
	if limit <= 0 {
		limit = DefaultOutputLimit
	}
	runCtx, cancel := context.WithCancel(ctx)
	h := &ProcessHandle{
		name:         spec.Name,
		ready:        spec.Ready,
		readyTimeout: spec.ReadyTimeout,
		cancel:       cancel,
		done:         make(chan struct{}),
		readyCh:      make(chan struct{}),
		stdout:       tailBuffer{limit: limit},
		stderr:       tailBuffer{limit: limit},
		forwardOut:   spec.Stdout,
		forwardErr:   spec.Stderr,
	}
	if h.ready == nil {
		h.markReady()
	}
	go h.run(runCtx, spec.Run)
	return h, nil
}

// run calls the process function and records its result. A panic is reported as the result's
// error so the handle always finishes.
func (h *ProcessHandle) run(ctx context.Context, run ProcessRunFunc) {
	var exit ProcessExit
	defer func() {
		if recovered := recover(); recovered != nil {
			exit = ProcessExit{ExitCode: -1, Err: fmt.Errorf("%w: %v", errUtils.ErrBackgroundStartFailed, recovered)}
		}
		h.finish(exit)
	}()
	exit = run(ctx, &streamWriter{h: h, stderr: false}, &streamWriter{h: h, stderr: true})
}

// finish records the result and releases the waiters.
func (h *ProcessHandle) finish(exit ProcessExit) {
	h.mu.Lock()
	h.result = ProcessResult{
		ExitCode: exit.ExitCode,
		Err:      exit.Err,
		Stdout:   h.stdout.String(),
		Stderr:   h.stderr.String(),
		Stopped:  h.stopped,
	}
	h.mu.Unlock()
	h.cancel()
	close(h.done)
}

// Name returns the name the process was started under.
func (h *ProcessHandle) Name() string {
	defer perf.Track(nil, "background.ProcessHandle.Name")()

	return h.name
}

// Done is closed when the process has exited and its result is available.
func (h *ProcessHandle) Done() <-chan struct{} {
	defer perf.Track(nil, "background.ProcessHandle.Done")()

	return h.done
}

// Running reports whether the process has not exited yet.
func (h *ProcessHandle) Running() bool {
	defer perf.Track(nil, "background.ProcessHandle.Running")()

	select {
	case <-h.done:
		return false
	default:
		return true
	}
}

// IsReady reports whether the process has become ready.
func (h *ProcessHandle) IsReady() bool {
	defer perf.Track(nil, "background.ProcessHandle.IsReady")()

	select {
	case <-h.readyCh:
		return true
	default:
		return false
	}
}

// WaitReady blocks until the process is ready, it exits before becoming ready, or the wait ends.
// A process that exits first fails with errUtils.ErrBackgroundExited; a wait that reaches its
// deadline (ReadyTimeout or the deadline of ctx) fails with errUtils.ErrBackgroundNotReady; a
// cancelled ctx returns its error. A process without a readiness check is ready once started.
func (h *ProcessHandle) WaitReady(ctx context.Context) error {
	defer perf.Track(nil, "background.ProcessHandle.WaitReady")()

	if h.IsReady() {
		return nil
	}
	if h.readyTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.readyTimeout)
		defer cancel()
	}
	select {
	case <-h.readyCh:
		return nil
	case <-h.done:
		// Readiness may have been reached by the last output before the exit.
		if h.IsReady() {
			return nil
		}
		return h.exitedError()
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return h.notReadyError()
		}
		return ctx.Err()
	}
}

func (h *ProcessHandle) exitedError() error {
	result := h.finished()
	builder := errUtils.Build(errUtils.ErrBackgroundExited).
		WithExplanationf("Background process `%s` exited with code %d before its readiness check matched.", h.name, result.ExitCode).
		WithContext("name", h.name).
		WithContext("exit_code", result.ExitCode).
		WithHint("Check the process output; the readiness pattern must match a line the process prints while it keeps running")
	if result.Err != nil {
		builder = builder.WithCause(result.Err)
	}
	return builder.Err()
}

func (h *ProcessHandle) notReadyError() error {
	builder := errUtils.Build(errUtils.ErrBackgroundNotReady).
		WithExplanationf("Background process `%s` is still running, but its output has not matched the readiness check.", h.name).
		WithContext("name", h.name).
		WithHint("Raise the readiness timeout, or check that the readiness pattern matches what the process prints")
	if h.readyTimeout > 0 {
		builder = builder.WithContext("timeout", h.readyTimeout.String())
	}
	return builder.Err()
}

// Wait blocks until the process exits and returns its result, or returns the error of ctx when
// the wait ends first. Wait does not stop the process.
func (h *ProcessHandle) Wait(ctx context.Context) (ProcessResult, error) {
	defer perf.Track(nil, "background.ProcessHandle.Wait")()

	select {
	case <-h.done:
		return h.finished(), nil
	case <-ctx.Done():
		return ProcessResult{}, ctx.Err()
	}
}

// finished returns the recorded result. It must only be called after done is closed.
func (h *ProcessHandle) finished() ProcessResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.result
}

// Stop cancels the process's context, which terminates its process group, and waits until the
// process has exited. Stopping a process that already exited is not an error, and Stop may be
// called more than once. When ctx is already done, Stop still waits up to a short grace period so
// the process is reaped; it fails with errUtils.ErrBackgroundStopFailed when the process does not
// exit in time.
func (h *ProcessHandle) Stop(ctx context.Context) error {
	defer perf.Track(nil, "background.ProcessHandle.Stop")()

	h.mu.Lock()
	if h.Running() {
		h.stopped = true
	}
	h.mu.Unlock()
	h.cancel()

	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), stopGracePeriod)
		defer cancel()
	}
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return errUtils.Build(errUtils.ErrBackgroundStopFailed).
			WithCause(ctx.Err()).
			WithExplanationf("Background process `%s` was asked to stop but has not exited.", h.name).
			WithContext("name", h.name).
			Err()
	}
}

// markReady releases the readiness waiters once.
func (h *ProcessHandle) markReady() {
	h.readyOnce.Do(func() { close(h.readyCh) })
}

// record keeps p in the stream's tail and evaluates the readiness check until it first matches.
func (h *ProcessHandle) record(stderr bool, p []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if stderr {
		h.stderr.write(p)
	} else {
		h.stdout.write(p)
	}
	if h.ready == nil || h.IsReady() {
		return
	}
	if h.ready.Matches(h.stdout.String(), h.stderr.String()) {
		h.markReady()
	}
}

// forward writes p to the live writer of its stream. A failing live writer must not end the
// process, so its error is ignored.
func (h *ProcessHandle) forward(stderr bool, p []byte) {
	w := h.forwardOut
	if stderr {
		w = h.forwardErr
	}
	if w == nil {
		return
	}
	h.forwardMu.Lock()
	defer h.forwardMu.Unlock()
	_, _ = w.Write(p)
}

// streamWriter is the writer a ProcessRunFunc receives for one stream.
type streamWriter struct {
	h      *ProcessHandle
	stderr bool
}

func (w *streamWriter) Write(p []byte) (int, error) {
	defer perf.Track(nil, "background.streamWriter.Write")()

	// WaitReady may release callers as soon as record matches this chunk.
	w.h.forward(w.stderr, p)
	w.h.record(w.stderr, p)
	return len(p), nil
}
