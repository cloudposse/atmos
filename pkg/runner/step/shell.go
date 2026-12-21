package step

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/schema"
)

const exitCodeMetadata = "exit_code"

// ShellHandler executes shell commands.
type ShellHandler struct {
	BaseHandler
}

func init() {
	Register(&ShellHandler{
		BaseHandler: NewBaseHandler("shell", CategoryCommand, false),
	})
}

// Validate checks that the step has required fields.
func (h *ShellHandler) Validate(step *schema.WorkflowStep) error {
	defer perf.Track(nil, "step.ShellHandler.Validate")()

	if err := h.ValidateOutput(step); err != nil {
		return err
	}
	if _, err := CompileCommandExpect(step); err != nil {
		return err
	}
	return h.ValidateRequired(step, "command", step.Command)
}

// Execute runs the shell command.
func (h *ShellHandler) Execute(ctx context.Context, step *schema.WorkflowStep, vars *Variables) (*StepResult, error) {
	defer perf.Track(nil, "step.ShellHandler.Execute")()

	command, err := h.ResolveCommand(ctx, step, vars)
	if err != nil {
		return nil, err
	}

	workDir, err := resolveShellWorkingDirectory(step, vars)
	if err != nil {
		return nil, err
	}

	envVars, err := h.resolveEnv(step, vars)
	if err != nil {
		return nil, err
	}

	// Compile `expect` before anything runs, so an invalid pattern fails the step.
	matcher, err := CompileCommandExpect(step)
	if err != nil {
		return nil, err
	}

	// Render a templated `output:` before anything runs, so an unknown mode fails the step.
	step, err = resolveOutputStep(step, vars)
	if err != nil {
		return nil, err
	}

	// Enforce the step's timeout: the interpreter and its child processes stop with the context.
	deadline, err := StartStepDeadline(ctx, step, vars)
	if err != nil {
		return nil, err
	}
	defer deadline.Stop()
	ctx = deadline.Context()

	// Terminal-attached or interactive steps need the session path for
	// platform-aware shell selection and direct terminal attachment.
	if step.Tty || step.Interactive {
		result, sessionErr := h.executeShellSessionStep(ctx, step, command, workDir, envVars)
		return result, deadline.Wrap(sessionErr)
	}

	// Get output mode - use default log mode if not in workflow context.
	mode := OutputMode(step.Output)
	if mode == "" {
		mode = OutputModeLog
	}

	writer := NewOutputModeWriter(mode, step.Name, step.Viewport, GetShowConfig(step, nil))
	writer.writers = vars.OutputWriters
	stdout, stderr, err := h.runInterpreter(ctx, writer, &shellRunSpec{stepName: step.Name, command: command, workDir: workDir, env: envVars, params: vars.ScriptArgs, stdin: vars.HookStdin.take()})
	result, runErr := shellExecutionResult(stdout, stderr, err, deadline, false)
	return result, CheckCommandExpect(matcher, result, runErr)
}

// shellRunSpec holds the resolved inputs for a single shell execution.
type shellRunSpec struct {
	stepName string
	command  string
	workDir  string
	env      []string
	// params are the positional parameters ($1, "$@"), which carry Git hook arguments.
	params []string
	// stdin is the input of the script. Nil leaves the process's standard input.
	stdin io.Reader
}

// runInterpreter executes a shell command through the in-process mvdan/sh
// interpreter with secret masking, replacing a host `sh -c` subprocess. This
// gives registry consumers (hooks, custom commands, parallel/matrix children)
// the same cross-platform, masked, exit-code-preserving shell semantics the
// workflow executor already used, instead of depending on the host `/bin/sh`.
func (h *ShellHandler) runInterpreter(ctx context.Context, writer *OutputModeWriter, spec *shellRunSpec) (string, string, error) {
	env := writer.ChildEnvironment(spec.env)
	if len(env) == 0 {
		env = nil
	}
	stdin := spec.stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	return writer.WithStdin(stdin).ExecuteWithIO(func(stdout, stderr io.Writer) error {
		// Streaming maskers hold back a possible secret prefix between reads so a secret split
		// across two writes is still masked. Flush before the output mode finishes the streams.
		masked := iolib.NewMaskedStreams(stdin, stdout, stderr)
		// External commands start through the process runner, so a step timeout or cancellation ends
		// each command's whole process tree and not only the command the script started.
		err := guard.LaunchWithCredentials(ctx, env, func(checked []string) error {
			return process.RunShellInterpreter(ctx, &process.ShellInterpreterSpec{
				Command: spec.command,
				Name:    spec.stepName,
				Dir:     spec.workDir,
				Env:     checked,
				Params:  spec.params,
				Stdin:   stdin,
				Stdout:  masked.Stdout,
				Stderr:  masked.Stderr,
			})
		})
		return masked.Finish(err)
	})
}

// getExitCode extracts exit code from error.
func getExitCode(err error) int {
	var exitCodeErr errUtils.ExitCodeError
	if errors.As(err, &exitCodeErr) {
		return exitCodeErr.Code
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
}

// executeShellSessionStep runs a terminal-attached or interactive step.
// Session steps produce no capturable output, so the StepResult carries an
// empty output and only the exit code.
func (h *ShellHandler) executeShellSessionStep(ctx context.Context, step *schema.WorkflowStep, command, workDir string, envVars []string) (*StepResult, error) {
	if step.Output != "" {
		log.Debug("Output mode ignored for shell session step", "step", step.Name, "output", step.Output)
	}

	err := process.RunShellSession(ctx, &process.ShellSessionSpec{
		Command:     command,
		Name:        step.Name,
		Dir:         workDir,
		Env:         envVars,
		TTY:         step.Tty,
		Interactive: step.Interactive,
		Launch:      guard.LaunchWithCredentials,
	})
	if guard.IsCredentialPolicyFailure(err) {
		return nil, err
	}
	if err != nil {
		return NewStepResult("").WithMetadata(exitCodeMetadata, getExitCode(err)), err
	}
	return NewStepResult("").WithMetadata(exitCodeMetadata, 0), nil
}

// ExecuteWithWorkflow runs the shell command with workflow context for output mode.
func (h *ShellHandler) ExecuteWithWorkflow(ctx context.Context, step *schema.WorkflowStep, vars *Variables, workflow *schema.WorkflowDefinition) (*StepResult, error) {
	defer perf.Track(nil, "step.ShellHandler.ExecuteWithWorkflow")()

	command, err := h.ResolveCommand(ctx, step, vars)
	if err != nil {
		return nil, err
	}

	workDir, err := resolveShellWorkingDirectory(step, vars)
	if err != nil {
		return nil, err
	}

	envVars, err := h.resolveEnv(step, vars)
	if err != nil {
		return nil, err
	}

	// Compile `expect` before anything runs, so an invalid pattern fails the step.
	matcher, err := CompileCommandExpect(step)
	if err != nil {
		return nil, err
	}

	// Render a templated `output:` before anything runs, so an unknown mode fails the step.
	step, err = resolveOutputStep(step, vars)
	if err != nil {
		return nil, err
	}

	// Enforce the step's timeout: the interpreter and its child processes stop with the context.
	deadline, err := StartStepDeadline(ctx, step, vars)
	if err != nil {
		return nil, err
	}
	defer deadline.Stop()
	ctx = deadline.Context()

	// Terminal-attached or interactive steps need the session path for
	// platform-aware shell selection and direct terminal attachment.
	if step.Tty || step.Interactive {
		result, sessionErr := h.executeShellSessionStep(ctx, step, command, workDir, envVars)
		return result, deadline.Wrap(sessionErr)
	}

	// Get output mode from step or workflow.
	mode := GetOutputMode(step, workflow)
	viewport := GetViewportConfig(step, workflow)
	show := GetShowConfig(step, workflow)

	writer := NewOutputModeWriter(mode, step.Name, viewport, show)
	writer.writers = vars.OutputWriters
	stdout, stderr, err := h.runInterpreter(ctx, writer, &shellRunSpec{stepName: step.Name, command: command, workDir: workDir, env: envVars, params: vars.ScriptArgs, stdin: vars.HookStdin.take()})
	result, runErr := shellExecutionResult(stdout, stderr, err, deadline, true)
	return result, CheckCommandExpect(matcher, result, runErr)
}

func (h *ShellHandler) resolveEnv(step *schema.WorkflowStep, vars *Variables) ([]string, error) {
	env := vars.EnvSlice()
	if len(env) == 0 {
		env = os.Environ()
	}
	if len(step.Env) == 0 {
		return env, nil
	}
	resolvedEnv, err := vars.ResolveStepEnvMap(step, step.Env)
	if err != nil {
		return nil, fmt.Errorf("step '%s': %w", step.Name, err)
	}
	for key, value := range resolvedEnv {
		env = envpkg.UpdateEnvVar(env, key, value)
	}
	return env, nil
}

func resolveShellWorkingDirectory(step *schema.WorkflowStep, vars *Variables) (string, error) {
	if step.WorkingDirectory == "" {
		return "", nil
	}
	workDir, err := vars.ResolveStepField(step, "working_directory", step.WorkingDirectory)
	if err != nil {
		return "", fmt.Errorf("step '%s': failed to resolve working_directory: %w", step.Name, err)
	}
	return workDir, nil
}

// shellExecutionResult preserves raw stream metadata while optionally trimming the primary value.
func shellExecutionResult(stdout, stderr string, err error, deadline *StepDeadline, trim bool) (*StepResult, error) {
	if err == nil {
		// The interpreter reports a background job that the deadline killed as success.
		err = deadline.Expired()
	}
	if err != nil {
		err = deadline.Wrap(err)
		return NewStepResult(stdout).
			WithError(stderr).
			WithMetadata("stdout", stdout).
			WithMetadata("stderr", stderr).
			WithMetadata(exitCodeMetadata, getExitCode(err)), err
	}

	value := stdout
	if trim {
		value = strings.TrimSpace(stdout)
	}
	return NewStepResult(value).
		WithMetadata("stdout", stdout).
		WithMetadata("stderr", stderr).
		WithMetadata(exitCodeMetadata, 0), nil
}
