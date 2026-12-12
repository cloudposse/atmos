package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/background"
	durationpkg "github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/expect"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// outputModeNone is the step output mode that discards a step's live output.
const outputModeNone = "none"

// ShellRunner starts `background: true` shell steps. It implements background.Runner. Each step
// runs in the in-process shell interpreter that foreground shell steps use, supervised by
// background.StartProcess: its output is masked, streamed live, and matched against the step's
// `ready:` check. Stopping the step cancels the interpreter's context, which terminates the
// process group of every command the script started, and waits until they have exited.
type ShellRunner struct {
	// DryRun starts nothing; the step is ready at once and stopping it is a no-op.
	DryRun bool
	// Stdout and Stderr receive the live output. When nil, the data and UI streams of pkg/io are
	// used, as for a foreground shell step.
	Stdout, Stderr io.Writer
}

var _ background.Runner = (*ShellRunner)(nil)

// Start launches the step's command (step.Command) in step.WorkingDirectory with env, and
// returns at once; it does not wait for readiness. The workflow executor resolves templates in
// the command, the working directory, and `timeout:` before calling Start.
func (r *ShellRunner) Start(ctx context.Context, step *schema.WorkflowStep, env []string) (background.Handle, error) {
	defer perf.Track(nil, "workflow.ShellRunner.Start")()

	matcher, err := expect.Compile(step.Ready.Expect())
	if err != nil {
		return nil, fmt.Errorf("%w: background shell step %q `ready`: %w", schema.ErrWorkflowControlStepInvalid, step.Name, err)
	}
	timeout, err := backgroundReadyTimeout(step)
	if err != nil {
		return nil, err
	}
	spec := &background.ProcessSpec{Name: step.Name, Ready: matcher, ReadyTimeout: timeout}
	if r.DryRun {
		spec.Ready = nil
		spec.Run = func(context.Context, io.Writer, io.Writer) background.ProcessExit { return background.ProcessExit{} }
	} else {
		spec.Run = shellProcessRun(step, env)
		spec.Stdout, spec.Stderr = r.liveWriters(step)
	}
	handle, err := background.StartProcess(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("%w: background shell step %q: %w", errUtils.ErrBackgroundStartFailed, step.Name, err)
	}
	return &shellHandle{ProcessHandle: handle}, nil
}

// backgroundReadyTimeout returns how long a background shell step may take to become ready: its
// `timeout:` when set, otherwise the same default a background container service gets.
func backgroundReadyTimeout(step *schema.WorkflowStep) (time.Duration, error) {
	raw := strings.TrimSpace(step.Timeout)
	if raw == "" {
		return readyTimeout, nil
	}
	timeout, err := durationpkg.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return 0, errUtils.Build(errUtils.ErrStepTimeoutInvalid).
			WithExplanationf("Background step '%s' sets timeout '%s', which is not a positive duration.", step.Name, raw).
			WithHint(durationpkg.Hint).
			WithContext("step", step.Name).
			WithContext("timeout", raw).
			Err()
	}
	return timeout, nil
}

// liveWriters returns where the step's output is shown while it runs.
func (r *ShellRunner) liveWriters(step *schema.WorkflowStep) (io.Writer, io.Writer) {
	if strings.TrimSpace(step.Output) == outputModeNone {
		return nil, nil
	}
	stdout, stderr := r.Stdout, r.Stderr
	if stdout == nil || stderr == nil {
		streams := iolib.GetContext()
		if stdout == nil {
			stdout = streams.Data()
		}
		if stderr == nil {
			stderr = streams.UI()
		}
	}
	return stdout, stderr
}

// shellProcessRun runs the step's command in the in-process shell interpreter. Output is masked
// before it reaches the supervisor, so both the live output and the kept tail are masked. The
// script reads no input: a background step must never compete with the terminal.
func shellProcessRun(step *schema.WorkflowStep, env []string) background.ProcessRunFunc {
	return func(ctx context.Context, stdout, stderr io.Writer) background.ProcessExit {
		level, err := u.GetNextShellLevel()
		if err != nil {
			return background.ProcessExit{ExitCode: 1, Err: err}
		}
		childEnv := append(append([]string{}, env...), fmt.Sprintf("ATMOS_SHLVL=%d", level))
		stdin := strings.NewReader("")
		masked := iolib.NewMaskedStreams(stdin, stdout, stderr)
		err = masked.Finish(process.RunShellInterpreter(ctx, &process.ShellInterpreterSpec{
			Command: step.Command,
			Name:    step.Name,
			Dir:     step.WorkingDirectory,
			Env:     childEnv,
			Stdin:   stdin,
			Stdout:  masked.Stdout,
			Stderr:  masked.Stderr,
		}))
		return background.ProcessExit{ExitCode: shellExitCode(err), Err: err}
	}
}

// shellExitCode returns the exit code the interpreter reported, 0 for success, and 1 otherwise.
func shellExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr errUtils.ExitCodeError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return 1
}

// shellHandle supervises a background shell step. Stopping it reports, as a warning, a step that
// became ready and later failed on its own, since nothing else would surface that failure; a step
// that failed before it was ready is already reported by the readiness wait.
type shellHandle struct {
	*background.ProcessHandle
}

// Stop stops the step and waits until its commands have exited.
func (h *shellHandle) Stop(ctx context.Context) error {
	defer perf.Track(nil, "workflow.shellHandle.Stop")()

	if err := h.ProcessHandle.Stop(ctx); err != nil {
		return err
	}
	if result, err := h.Wait(context.WithoutCancel(ctx)); err == nil && !result.Stopped && result.Err != nil && h.IsReady() {
		log.Warn("Background step exited before it was stopped", "step", h.Name(), "exit_code", result.ExitCode, "error", result.Err)
	}
	return nil
}

// PrepareBackgroundStep returns the step a background Runner starts. A shell step gets the
// executor's resolved command and working directory and its rendered `timeout:` (resolveTimeout
// renders a templated value and may be nil); other types are returned unchanged. A background
// shell step runs on the host, so a workflow container that would wrap it is rejected; the step
// can opt out with `container: false`.
func PrepareBackgroundStep(def *schema.WorkflowDefinition, step *schema.WorkflowStep, command, workDir string, resolveTimeout func(string) (string, error)) (*schema.WorkflowStep, error) {
	defer perf.Track(nil, "workflow.PrepareBackgroundStep")()

	if strings.TrimSpace(step.Type) != schema.TaskTypeShell {
		return step, nil
	}
	if def != nil && def.Container != nil && def.Container.IsEnabled() && !StepContainerDisabled(step) {
		return nil, fmt.Errorf("%w: background shell step %q runs on the host, but the workflow runs its steps in a container; set `container: false` on the step",
			schema.ErrWorkflowControlStepInvalid, step.Name)
	}
	prepared := *step
	prepared.Command = command
	prepared.WorkingDirectory = workDir
	if resolveTimeout != nil && strings.TrimSpace(prepared.Timeout) != "" {
		rendered, err := resolveTimeout(prepared.Timeout)
		if err != nil {
			return nil, errUtils.Build(errUtils.ErrStepTimeoutInvalid).
				WithCause(err).
				WithContext("step", step.Name).
				WithContext("timeout", prepared.Timeout).
				Err()
		}
		prepared.Timeout = rendered
	}
	return &prepared, nil
}
