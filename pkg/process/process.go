package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	metricsprocess "github.com/cloudposse/atmos/pkg/metrics/process"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Runner executes a task and returns the observed process result.
type Runner interface {
	Run(ctx context.Context, spec TaskSpec) Result
}

// TaskSpec describes a subprocess invocation.
type TaskSpec struct {
	Command string
	// Path optionally supplies an already-resolved executable. Command remains argv[0], and
	// Env remains the child's exported environment rather than the shell's lookup environment.
	Path    string
	Args    []string
	Dir     string
	Env     []string
	Streams Streams
	DryRun  bool
	// SkipMetrics leaves the subprocess's resource usage out of the end-of-invocation summary.
	// Steps that report their own result, such as shell and atmos steps, set it so running them
	// through the runner does not add a "Total for this invocation" line they never printed.
	SkipMetrics bool
	// Interrupt selects what happens to the running child when Atmos receives SIGINT or SIGTERM.
	// The zero value keeps the default: the child's process tree is terminated.
	Interrupt InterruptPolicy
	// ForwardSignals preserves an owned shutdown signal during context cancellation.
	// Callers must retain signal ownership until the child and their cleanup finish.
	ForwardSignals bool
	// DirectChild keeps the child in the caller's group and targets only its process handle.
	DirectChild bool
	// ShutdownEscalation lists signals sent, childShutdownGrace apart, to a direct child that
	// survives a forwarded shutdown signal before it is killed. Interactive shells ignore
	// SIGTERM, so they receive SIGHUP here and can still run their own exit handling.
	ShutdownEscalation []os.Signal
}

// Streams contains the standard streams passed to a subprocess.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Result contains the outcome of a subprocess invocation.
type Result struct {
	Command      string
	Args         []string
	ExitCode     int
	Err          error
	Started      bool
	Canceled     bool
	Signaled     bool
	Signal       string
	SignalNumber int
	// InputErr and OutputErr record I/O failures separately from cancellation when
	// ForwardSignals is enabled.
	InputErr  error
	OutputErr error
	// ShutdownForwarded records successful signal forwarding (or terminal delivery),
	// rather than cancellation that arrived only after the child completed.
	ShutdownForwarded bool
	StartedAt         time.Time
	FinishedAt        time.Time
	// Metrics captures the subprocess tree's (this command plus any children,
	// e.g. terraform plus its provider plugins) resource usage, collected
	// from cmd.ProcessState once cmd.Wait() returns. Nil when the process
	// never started (e.g. cmd.Start() failed or DryRun was set).
	Metrics *metricsprocess.ProcessMetrics
}

// Success reports whether the subprocess completed with exit code 0.
func (r Result) Success() bool {
	return r.Err == nil && r.ExitCode == 0
}

// DefaultRunner executes tasks with os/exec.
type DefaultRunner struct{}

// NewDefaultRunner returns a Runner backed by os/exec.
func NewDefaultRunner() Runner {
	return DefaultRunner{}
}

// Run executes spec with context-aware cancellation and exit-code preservation.
func (r DefaultRunner) Run(ctx context.Context, spec TaskSpec) Result { //nolint:gocritic // hugeParam: the public Runner interface takes TaskSpec by value.
	defer perf.Track(nil, "process.DefaultRunner.Run")()

	return r.run(ctx, &spec, (*exec.Cmd).Wait)
}

// run accepts the wait operation so tests can synchronize shutdown after reaping.
func (r DefaultRunner) run(ctx context.Context, spec *TaskSpec, wait func(*exec.Cmd) error) (result Result) {
	if ctx == nil {
		ctx = context.Background()
	}

	result = Result{
		Command:  spec.Command,
		Args:     append([]string{}, spec.Args...),
		ExitCode: 0,
	}
	defer func() {
		result.FinishedAt = time.Now()
	}()

	if spec.DryRun {
		return result
	}

	command, err := resolveCommand(spec)
	if err == nil {
		err = gracefulStartError(ctx, spec.Interrupt)
	}
	if err != nil {
		result.Err = fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrProcessStartFailed, err)
		result.ExitCode = -1
		return result
	}
	executionCtx, cancel := executionContext(ctx, spec.Interrupt)
	defer cancel()
	cmd := buildCommand(executionCtx, command, spec)
	var inputErrors, outputErrors *streamErrors
	if spec.ForwardSignals {
		inputErrors = trackInputErrors(cmd)
		outputErrors = trackOutputErrors(cmd)
	}

	group := prepareChildGroup(executionCtx, cmd, spec)
	if err := cmd.Start(); err != nil {
		result.Err = fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrProcessStartFailed, err)
		result.ExitCode = -1
		return result
	}
	result.Started = true
	result.StartedAt = time.Now()
	group.started(cancel)
	leaveGracefulStop := group.joinGracefulStop(spec.Command, spec.Interrupt)

	err = group.tolerateWaitDelay(ctx, wait(cmd))
	result.ShutdownForwarded = group.shutdownForwarded.Load()
	leaveGracefulStop()
	group.finished()
	recordStreamErrors(&result, inputErrors, outputErrors)
	outcomeCtx, err := reconcileWaitOutcome(ctx, executionCtx, cmd, &result, err)
	recordWaitOutcome(outcomeCtx, cmd, &result, err, !spec.SkipMetrics)
	return result
}

// prepareChildGroup normally isolates the process tree unless a terminal or the
// caller requires the direct child to remain in the parent's group.
func prepareChildGroup(ctx context.Context, cmd *exec.Cmd, spec *TaskSpec) *childGroup {
	var group *childGroup
	if spec.DirectChild {
		group = &childGroup{cmd: cmd, escalation: spec.ShutdownEscalation}
	} else {
		group = newChildGroup(cmd)
	}
	if spec.ForwardSignals {
		group.forwardCancellationSignal(ctx)
	}
	return group
}

// recordStreamErrors collects I/O failures after the child and its stream copies finish.
func recordStreamErrors(result *Result, inputErrors, outputErrors *streamErrors) {
	if inputErrors != nil {
		result.InputErr = inputErrors.err()
	}
	if outputErrors != nil {
		result.OutputErr = outputErrors.err()
	}
}

// reconcileWaitOutcome preserves independent stream failures and a handled shutdown's exit status.
func reconcileWaitOutcome(ctx, executionCtx context.Context, cmd *exec.Cmd, result *Result, err error) (context.Context, error) {
	// CommandContext may report cancellation after a signal handler exits zero.
	// Report independent I/O failures even when Wait preferred cancellation.
	if result.ShutdownForwarded &&
		errors.Is(err, executionCtx.Err()) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		result.Canceled = ctx.Err() != nil
		return context.WithoutCancel(ctx), errors.Join(result.InputErr, result.OutputErr)
	}
	for _, streamErr := range []error{result.InputErr, result.OutputErr} {
		if streamErr != nil && !errors.Is(err, streamErr) {
			err = errors.Join(err, streamErr)
		}
	}
	return ctx, err
}

// buildCommand prepares the exec.Cmd for spec under the execution context.
func buildCommand(ctx context.Context, command string, spec *TaskSpec) *exec.Cmd {
	//nolint:gosec // The runner executes exactly the command its caller configured.
	cmd := exec.CommandContext(ctx, command, spec.Args...)
	cmd.Args[0] = spec.Command
	applyWindowsCmdExeQuoting(cmd, spec.Command, spec.Args)
	cmd.Dir = spec.Dir
	if spec.Env != nil {
		cmd.Env = append([]string{}, spec.Env...)
	}
	cmd.Stdin = spec.Streams.Stdin
	cmd.Stdout = writerOrDiscard(spec.Streams.Stdout)
	cmd.Stderr = writerOrDiscard(spec.Streams.Stderr)
	return cmd
}

// recordWaitOutcome fills result from the finished command and its Wait error. The command's
// resource usage joins the process-wide summary when accumulate is set.
func recordWaitOutcome(ctx context.Context, cmd *exec.Cmd, result *Result, err error, accumulate bool) {
	// Collect subprocess-tree metrics unconditionally, once, regardless of
	// success/failure — cmd.ProcessState is populated by Wait() either way,
	// and callers (e.g. the exec-metadata upload) need usage data even for a
	// failed run. Accumulate into the process-wide running total so the
	// end-of-invocation aggregate summary (DisplayFinalSummary) covers every
	// subprocess spawned during the whole atmos run, not just the last one.
	result.Metrics = metricsprocess.CollectFromProcessState(cmd, time.Since(result.StartedAt))
	if accumulate {
		metricsprocess.Accumulate(result.Metrics)
	}
	if err == nil {
		return
	}

	result.Err = fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrProcessWaitFailed, err)
	result.ExitCode = exitCode(err)
	result.Signaled, result.SignalNumber, result.Signal = exitSignal(err)
	if ctxErr := ctx.Err(); ctxErr != nil {
		result.Canceled = true
		result.Err = errors.Join(result.Err, ctxErr)
	}
}

// resolveCommand searches the invocation environment relative to its working
// directory. Absolute lookup results prevent exec.Cmd from applying Dir twice.
func resolveCommand(spec *TaskSpec) (string, error) {
	if spec.Path != "" {
		return spec.Path, nil
	}
	if spec.Env == nil {
		return spec.Command, nil
	}
	return LookPath(spec.Dir, spec.Env, spec.Command)
}

func writerOrDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitStatusCode(exitErr)
	}
	return -1
}

func exitSignal(err error) (bool, int, string) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitSignalStatus(exitErr)
	}
	return false, 0, ""
}

// OSStreams returns streams connected to the current process standard streams.
func OSStreams() Streams {
	return Streams{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
}
