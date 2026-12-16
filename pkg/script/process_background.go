package script

import (
	"context"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
)

// RunStreamingProcess runs call once without keeping its output: stdout and stderr go only to
// call.Stdout and call.Stderr, which a background supervisor bounds. Stdin, StdinFile, and
// StdoutFile behave as for RunProcess. Check, Policy, and Expect are not applied; the caller
// applies the exit policy with StreamingProcessError once the process has exited. The returned
// error reports a call that cannot start (a done ctx, empty argv, or an unusable file) or a stdout
// file that was not written completely.
func RunStreamingProcess(ctx context.Context, runner process.Runner, call *ProcessCall) (process.Result, error) {
	defer perf.Track(nil, "script.RunStreamingProcess")()

	if err := runnable(ctx, call); err != nil {
		return process.Result{ExitCode: -1}, err
	}
	streams := &processStreams{spec: process.Streams{Stdout: call.Stdout, Stderr: call.Stderr}}
	if call.Stdin != nil && call.StdinFile != "" {
		return process.Result{ExitCode: -1}, serviceFailure(errUtils.ErrScriptInvalidArgument, nil, "stdin and stdin_file are mutually exclusive")
	}
	if call.Stdin != nil {
		streams.spec.Stdin = strings.NewReader(*call.Stdin)
	}
	defer func() { _ = streams.close() }()
	if err := streams.openInput(call); err != nil {
		return process.Result{ExitCode: -1}, err
	}
	if backgroundStdinIsTerminal(streams.spec.Stdin) {
		// A child reading the terminal must stay in the terminal's foreground process group, so
		// Atmos cannot signal its process tree as a unit. A grandchild could then outlive cancel()
		// and keep its output open, and the child would compete with the script for the terminal.
		// The check runs before stdout_file is opened, so a rejected call leaves that file intact.
		return process.Result{ExitCode: -1}, serviceFailure(errUtils.ErrScriptInvalidArgument, nil,
			"stdin_file %q is a terminal; a background process cannot read from a terminal", call.StdinFile)
	}
	if err := streams.openOutput(call); err != nil {
		return process.Result{ExitCode: -1}, err
	}
	result := runner.Run(ctx, process.TaskSpec{
		Command: call.Argv[0], Args: call.Argv[1:], Dir: call.Dir, Env: ProcessEnvironment(call.Env, nil),
		Streams: streams.spec,
	})
	return result, streams.close()
}

// backgroundStdinIsTerminal reports whether the stdin a background process would read is a
// terminal. It is a variable so tests can stub the check.
var backgroundStdinIsTerminal = func(stdin io.Reader) bool {
	file, ok := stdin.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

// StreamingProcessError applies call's exit policy to a process run by RunStreamingProcess, as
// RunProcess does: with Check set, a non-zero exit fails with errUtils.ErrScriptProcessFailed,
// and a process that could not start fails regardless of Check. Output holds the kept tail of the
// streams; the tail of stderr is attached only when stderr was not streamed to the user.
func StreamingProcessError(call *ProcessCall, result *process.Result, output *ProcessOutput) error {
	defer perf.Track(nil, "script.StreamingProcessError")()

	check := call.Check && (!call.AllowPlanChanges || result.ExitCode != 2)
	if result.Success() || (!check && normalNonzeroExit(result)) {
		return nil
	}
	return processFailure(call, result, output)
}
