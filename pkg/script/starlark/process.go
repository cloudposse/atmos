package starlark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/api"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/script"
	"github.com/cloudposse/atmos/pkg/script/starlark/internal/convert"
)

func (s *session) exec(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.execScoped(thread, b, args, kwargs, s.executionScope(thread))
}

type processScope struct {
	dir string
	env []string
}

const (
	outputStreamMode   = "stream"
	outputCaptureMode  = "capture"
	outputViewportMode = "viewport"
)

// runOptions are the subprocess policies shared by exec.run, component.exec, and atmos.*.
type runOptions struct {
	check  bool
	output string
}

func newRunOptions() runOptions { return runOptions{check: true, output: outputStreamMode} }

// streaming reports whether subprocess output is forwarded to the step output. The viewport mode
// shows the output live as well, so it counts as streaming.
func (o *runOptions) streaming() (bool, error) {
	switch o.output {
	case outputStreamMode, outputCaptureMode, outputViewportMode:
		return o.output != outputCaptureMode, nil
	default:
		return false, invalidArg("output must be %q, %q, or %q, got %q", outputStreamMode, outputCaptureMode, outputViewportMode, o.output)
	}
}

// viewport reports whether the output is shown in the host's live viewport.
func (o *runOptions) viewport() bool { return o.output == outputViewportMode }

func (s *session) execScoped(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple, scope processScope) (starlark.Value, error) {
	a := newExecArgs(scope.dir)
	if err := a.unpack(b, args, kwargs); err != nil {
		return nil, err
	}
	if err := a.validateBackground(); err != nil {
		return nil, err
	}
	call, err := s.execCall(thread, &a, scope)
	if err != nil {
		return nil, err
	}
	if a.background {
		return s.startBackground(thread, &a, call)
	}
	return s.runProcess(thread, call)
}

// execArgs are the arguments of exec.run and component.exec, before conversion.
type execArgs struct {
	argv    starlark.Value
	input   starlark.Value
	env     *starlark.Dict
	dir     string
	opts    runOptions
	timeout string
	retry   starlark.Value
	expect  starlark.Value
	files   processFileArgs
	// background starts the process under the background supervisor and returns a handle;
	// ready is its readiness check.
	background bool
	ready      starlark.Value
}

func newExecArgs(dir string) execArgs {
	return execArgs{input: starlark.None, dir: dir, opts: newRunOptions(), retry: starlark.None, expect: starlark.None, files: newProcessFileArgs(), ready: starlark.None}
}

func (a *execArgs) unpack(b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) error {
	return starlark.UnpackArgs(b.Name(), args, kwargs, "argv", &a.argv, "working_directory?", &a.dir, "env?", &a.env,
		"output?", &a.opts.output, "check?", &a.opts.check, "timeout?", &a.timeout, "retry?", &a.retry, "stdin?", &a.input,
		"expect?", &a.expect, "stdout_file?", &a.files.stdout, "stdin_file?", &a.files.stdin, "mode?", &a.files.mode,
		"background?", &a.background, "ready?", &a.ready)
}

// execCall converts and validates the arguments of exec.run into a process call.
func (s *session) execCall(thread *starlark.Thread, a *execArgs, scope processScope) (*processCall, error) {
	call, err := s.execCommand(thread, a, scope)
	if err != nil {
		return nil, err
	}
	files, err := s.processFiles(thread, &a.files)
	if err != nil {
		return nil, err
	}
	if call.stdin != nil && files.stdin != "" {
		return nil, invalidArg("stdin and stdin_file are mutually exclusive")
	}
	call.stdinFile, call.stdoutFile = files.stdin, files.stdout
	if call.expect, err = processExpect(thread, a.expect, files.stdout != nil); err != nil {
		return nil, err
	}
	return call, nil
}

// execCommand converts the command, its environment, input, and output policies.
func (s *session) execCommand(thread *starlark.Thread, a *execArgs, scope processScope) (*processCall, error) {
	stdin, err := convert.ProcessInput(a.input)
	if err != nil {
		return nil, err
	}
	policy, err := s.processPolicy(thread, a.timeout, a.retry)
	if err != nil {
		return nil, err
	}
	command, err := processArgv(a.argv)
	if err != nil {
		return nil, err
	}
	env, err := processEnv(s.osEnvironment(thread, scope.env), a.env)
	if err != nil {
		return nil, err
	}
	stream, err := a.opts.streaming()
	if err != nil {
		return nil, err
	}
	dir := a.dir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(scope.dir, dir)
	}
	return &processCall{stdin: stdin, argv: command, dir: dir, env: env, check: a.opts.check, stream: stream, viewport: a.opts.viewport(), policy: policy}, nil
}

type processCall struct {
	stdin            *string
	argv             []string
	dir              string
	env              []string
	check, stream    bool
	viewport         bool
	allowPlanChanges bool
	policy           api.ExecutionPolicy
	// atmos marks a nested Atmos invocation: its exit code for a policy denial is recognized and
	// reported, and label names the command in failures and progress output.
	atmos bool
	label string
	// dataHint overrides the hint shown when result.data is read from non-JSON stdout.
	dataHint string
	// stdinFile and stdoutFile connect the child's stdin and stdout to files.
	stdinFile  string
	stdoutFile *script.OutputFile
	// expect holds output criteria that a zero exit must also satisfy.
	expect *expect.Matcher
}

func (c *processCall) displayLabel() string {
	if c.label != "" {
		return c.label
	}
	return strings.Join(c.argv, " ")
}

// childEnvironment adds the toolchain and the host's rendering preferences to a child's env.
func (s *session) childEnvironment(env []string, stream bool) []string {
	env = s.tools.Environment(env)
	if s.spec.ChildEnvironment != nil {
		env = s.spec.ChildEnvironment(env, stream)
	}
	return env
}

func (s *session) runProcess(thread *starlark.Thread, call *processCall) (starlark.Value, error) {
	env := s.childEnvironment(call.env, call.stream)
	process := &script.ProcessCall{
		Stdin: call.stdin, Argv: call.argv, Dir: call.dir, Env: env,
		Check: call.check, Stream: call.stream, AllowPlanChanges: call.allowPlanChanges,
		Policy: call.policy, Label: call.label, NestedAtmos: call.atmos,
		StdinFile: call.stdinFile, StdoutFile: call.stdoutFile, Expect: call.expect,
	}
	var result script.ProcessOutput
	err := s.withProcessOutput(thread, call.viewport, call.displayLabel(), func(stdout, stderr io.Writer) error {
		process.Stdout, process.Stderr = stdout, stderr
		var runErr error
		result, runErr = script.RunProcess(threadContext(thread), s.engine.runner, process)
		return runErr
	})
	if err != nil {
		return nil, s.processError(thread, call, err)
	}
	processResult := newProcessResult(result, call.atmos)
	if call.dataHint != "" {
		processResult.hint = call.dataHint
	}
	return processResult, nil
}

// withProcessOutput runs fn with the writers that a process's output goes to: the host's viewport
// when it is requested and available, and otherwise the step output. Parallel tasks stream instead
// of using the viewport, because their output is attributed line by line and one terminal cannot
// host several viewports.
func (s *session) withProcessOutput(thread *starlark.Thread, viewport bool, label string, fn func(stdout, stderr io.Writer) error) error {
	if viewport && s.spec.Viewport != nil && thread.Local(outputKey) == nil && thread.Local(activeSpinnerKey) == nil {
		return s.spec.Viewport(label, fn)
	}
	return fn(s.writer(thread, stdoutStream), s.writer(thread, stderrStream))
}

// processError classifies a failed process call. A timeout names the command and the limit; the
// script's own cancellation is left as it is.
func (s *session) processError(thread *starlark.Thread, call *processCall, err error) error {
	return classifyProcessError(thread, err, call.policy.Timeout, "exec.run", fmt.Sprintf("command %q", strings.Join(call.argv, " ")))
}

// classifyProcessError reports a failed process or an unusable process file as a Starlark failure,
// and a timeout by naming the builtin, what timed out, and the limit. The script's own
// cancellation is left as it is.
func classifyProcessError(thread *starlark.Thread, err error, timeout time.Duration, builtin, subject string) error {
	switch {
	case errors.Is(err, errUtils.ErrScriptProcessFailed):
		return failWith(errUtils.ErrStarlarkProcessFailed, err, "%s", err)
	case errors.Is(err, errUtils.ErrProcessFileInvalid):
		return failWith(errUtils.ErrProcessFileInvalid, err, "%s", err)
	case errors.Is(err, context.DeadlineExceeded) && timeout > 0 && threadContext(thread).Err() == nil:
		if frame := thread.CallFrame(0); frame.Name != "" {
			builtin = frame.Name
		}
		return failWith(errUtils.ErrStarlarkProcessFailed, err, "%s: %s timed out after %s", builtin, subject, timeout)
	}
	return err
}

func processArgv(argv starlark.Value) ([]string, error) {
	if _, isString := argv.(starlark.String); isString {
		return nil, withHint(invalidArg("argv must be a list of strings, got a string"), `Pass a list, e.g. exec.run(["ls", "-l"]).`)
	}
	values, err := sequence(argv)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, invalidArg("argv must not be empty")
	}
	command := make([]string, len(values))
	for i, value := range values {
		str, ok := starlark.AsString(value)
		if !ok {
			return nil, invalidArg("argv[%d] must be a string", i)
		}
		command[i] = str
	}
	return command, nil
}

// processEnv applies per-call environment entries to base. A None value removes the variable,
// including every inherited occurrence; any other value must be a string.
func processEnv(base []string, extra *starlark.Dict) ([]string, error) {
	values := make(map[string]string)
	var unset []string
	if extra != nil {
		for _, item := range extra.Items() {
			key, keyOK := starlark.AsString(item[0])
			if !keyOK {
				return nil, invalidArg("process env must contain strings or None, got a %s key", item[0].Type())
			}
			if item[1] == starlark.None {
				unset = append(unset, key)
				continue
			}
			value, valueOK := starlark.AsString(item[1])
			if !valueOK {
				return nil, invalidArg("process env must contain strings or None, got a %s for %q", item[1].Type(), key)
			}
			values[key] = value
		}
	}
	return script.EditProcessEnvironment(base, values, unset), nil
}
