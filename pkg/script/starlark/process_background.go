package starlark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/background"
	durationpkg "github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

// processHandleAttrs lists the attributes of a process handle in sorted order.
var processHandleAttrs = []string{"argv", "cancel", "name", "ready", "running", "wait", "wait_ready"}

// processHandle is the value exec.run(..., background=True) returns. The process runs under
// background.StartProcess; the handle waits for readiness or exit and cancels the process group.
// The process may still be running while other tasks see the handle, so Freeze is a no-op and
// the state lives in the supervisor, which is safe for concurrent use.
type processHandle struct {
	s       *session
	call    *processCall
	process *background.ProcessHandle
	// checkCall applies exec.run's exit policy to the finished process.
	checkCall *script.ProcessCall
	// result and runErr are written by the process goroutine before the supervisor's Done
	// channel closes, and read only after it.
	result process.Result
	runErr error
}

var _ starlark.HasAttrs = (*processHandle)(nil)

// startBackground starts a process call under the background supervisor and returns its handle.
// Cancellation is registered on the thread's defer stack, so the process is stopped when the
// enclosing script or task finishes, after the deferred calls the script registers later.
func (s *session) startBackground(thread *starlark.Thread, a *execArgs, call *processCall) (starlark.Value, error) {
	ready, err := processReady(a.ready, call.stdoutFile != nil)
	if err != nil {
		return nil, err
	}
	h := &processHandle{s: s, call: call}
	env := s.childEnvironment(call.env, call.stream)
	base := script.ProcessCall{
		Stdin: call.stdin, Argv: call.argv, Dir: call.dir, Env: env, Check: call.check, Stream: call.stream,
		AllowPlanChanges: call.allowPlanChanges, Label: call.label, NestedAtmos: call.atmos,
		StdinFile: call.stdinFile, StdoutFile: call.stdoutFile,
	}
	spec := &background.ProcessSpec{Name: call.displayLabel(), Ready: ready, Run: h.runFunc(&base)}
	if call.stream {
		spec.Stdout, spec.Stderr = s.writer(thread, stdoutStream), s.writer(thread, stderrStream)
		base.Stdout, base.Stderr = spec.Stdout, spec.Stderr
	}
	h.checkCall = &base
	h.process, err = background.StartProcess(threadContext(thread), spec)
	if err != nil {
		return nil, failWith(errUtils.ErrBackgroundStartFailed, err, "exec.run: cannot start %s in the background: %s", call.displayLabel(), err)
	}
	stack := deferStackOf(thread)
	stack.calls = append(stack.calls, &deferred{fn: starlark.NewBuiltin("exec.run.cancel", h.cancel)})
	return h, nil
}

// runFunc returns the supervisor's run function: it runs the call once through the session's
// process runner, streaming into the supervisor's writers.
func (h *processHandle) runFunc(base *script.ProcessCall) background.ProcessRunFunc {
	return func(ctx context.Context, stdout, stderr io.Writer) background.ProcessExit {
		call := *base
		call.Stdout, call.Stderr = stdout, stderr
		h.result, h.runErr = script.RunStreamingProcess(ctx, h.s.engine.runner, &call)
		err := h.runErr
		if err == nil {
			err = h.result.Err
		}
		return background.ProcessExit{ExitCode: h.result.ExitCode, Err: err}
	}
}

// waitReady blocks until the process is ready and returns the handle.
func (h *processHandle) waitReady(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	timeoutValue := starlark.Value(starlark.None)
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "timeout?", &timeoutValue); err != nil {
		return nil, err
	}
	ctx := threadContext(t)
	if timeoutValue != starlark.None {
		raw, ok := starlark.AsString(timeoutValue)
		timeout, err := durationpkg.ParseString(raw)
		if !ok || err != nil || timeout <= 0 {
			return nil, invalidArg("wait_ready: timeout must be a positive duration such as \"30s\"")
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := h.process.WaitReady(ctx); err != nil {
		return nil, h.readyError(err)
	}
	return h, nil
}

// readyError classifies a failed readiness wait.
func (h *processHandle) readyError(err error) error {
	label := h.call.displayLabel()
	switch {
	case errors.Is(err, errUtils.ErrBackgroundExited):
		if !h.result.Started {
			cause := h.runErr
			if cause == nil {
				cause = h.result.Err
			}
			return failWith(errUtils.ErrBackgroundStartFailed, err, "exec.run: %s could not start: %v", label, cause)
		}
		return withDetail(failWith(errUtils.ErrBackgroundExited, err, "exec.run: %s exited with code %d before it was ready", label, h.result.ExitCode),
			"Call wait() on the handle to read the process output.")
	case errors.Is(err, errUtils.ErrBackgroundNotReady):
		return failWith(errUtils.ErrBackgroundNotReady, err, "exec.run: %s did not become ready before the timeout", label)
	}
	return err
}

// wait blocks until the process exits and returns its process_result, applying check= as
// exec.run does. A process stopped by cancel() is not checked: its exit was requested.
func (h *processHandle) wait(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := starlark.UnpackArgs(b.Name(), args, kwargs); err != nil {
		return nil, err
	}
	finished, err := h.process.Wait(threadContext(t))
	if err != nil {
		return nil, err
	}
	output := script.ProcessOutput{Stdout: finished.Stdout, Stderr: finished.Stderr, ExitCode: finished.ExitCode}
	output.PolicyDenied = h.call.atmos && h.result.ExitCode == errUtils.ExitCodePolicyDenied
	if finished.Stopped {
		return newProcessResult(output, h.call.atmos), nil
	}
	if h.runErr != nil {
		return nil, h.s.processError(t, h.call, h.runErr)
	}
	if err := script.StreamingProcessError(h.checkCall, &h.result, &output); err != nil {
		return nil, h.s.processError(t, h.call, err)
	}
	return newProcessResult(output, h.call.atmos), nil
}

// cancel stops the process group and waits for it to exit. It is idempotent and returns None.
func (h *processHandle) cancel(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := starlark.UnpackArgs(b.Name(), args, kwargs); err != nil {
		return nil, err
	}
	if err := h.process.Stop(threadContext(t)); err != nil {
		return nil, failWith(errUtils.ErrBackgroundStopFailed, err, "exec.run: %s did not stop: %s", h.call.displayLabel(), err)
	}
	return starlark.None, nil
}

// String describes the handle.
func (h *processHandle) String() string {
	defer perf.Track(nil, "starlark.processHandle.String")()

	return fmt.Sprintf("process_handle(name = %q, running = %t)", h.call.displayLabel(), h.process.Running())
}

// Type names the value.
func (h *processHandle) Type() string {
	defer perf.Track(nil, "starlark.processHandle.Type")()

	return "process_handle"
}

// Freeze is a no-op: the process keeps running, and its state lives in the supervisor.
func (h *processHandle) Freeze() {
	defer perf.Track(nil, "starlark.processHandle.Freeze")()
}

// Truth reports that a process handle is always truthy.
func (h *processHandle) Truth() starlark.Bool {
	defer perf.Track(nil, "starlark.processHandle.Truth")()

	return true
}

// Hash is unsupported: the handle's state changes.
func (h *processHandle) Hash() (uint32, error) {
	defer perf.Track(nil, "starlark.processHandle.Hash")()

	return 0, invalidArg("unhashable type: process_handle")
}

// Attr returns the handle's attributes and methods.
func (h *processHandle) Attr(name string) (starlark.Value, error) {
	defer perf.Track(nil, "starlark.processHandle.Attr")()

	switch name {
	case "wait_ready":
		return starlark.NewBuiltin("process_handle.wait_ready", h.waitReady), nil
	case "wait":
		return starlark.NewBuiltin("process_handle.wait", h.wait), nil
	case "cancel":
		return starlark.NewBuiltin("process_handle.cancel", h.cancel), nil
	case "name":
		return starlark.String(h.call.displayLabel()), nil
	case "argv":
		values := make([]starlark.Value, len(h.call.argv))
		for i, arg := range h.call.argv {
			values[i] = starlark.String(arg)
		}
		list := starlark.NewList(values)
		list.Freeze()
		return list, nil
	case "running":
		return starlark.Bool(h.process.Running()), nil
	case "ready":
		return starlark.Bool(h.process.IsReady()), nil
	}
	return nil, nil
}

// AttrNames lists the handle's attributes.
func (h *processHandle) AttrNames() []string {
	defer perf.Track(nil, "starlark.processHandle.AttrNames")()

	return slices.Clone(processHandleAttrs)
}
