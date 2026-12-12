package script

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"

	cockroach "github.com/cockroachdb/errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/api"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
)

// ProcessCall describes a host command after language-specific argument conversion.
// Env is explicit; an empty environment never inherits the Atmos process environment.
type ProcessCall struct {
	// Stdin contains replayable input. Nil leaves the child stdin disconnected.
	// Input must never be included in command labels or diagnostics.
	Stdin            *string
	Argv             []string
	Dir              string
	Env              []string
	Check, Stream    bool
	AllowPlanChanges bool
	Stdout, Stderr   io.Writer
	Policy           api.ExecutionPolicy
	// Label names the command in failures; the executable (argv[0]) when empty. Nested Atmos
	// calls set it to the readable `atmos <args>` form, because argv[0] is the binary's path.
	Label string
	// NestedAtmos marks argv as an Atmos invocation. Its exit code errUtils.ExitCodePolicyDenied
	// then means a policy denied the command, and a failure is reported as such.
	NestedAtmos bool
	// StdinFile names a file that becomes the child's stdin. It is opened for every attempt, so a
	// retry replays it. It must not be combined with Stdin, and its path never appears in labels.
	StdinFile string
	// StdoutFile sends the child's stdout directly to a file, which is created or truncated for
	// every attempt. Stdout is then neither captured nor streamed, and ProcessOutput.Stdout is empty.
	StdoutFile *OutputFile
	// Expect holds command-output criteria that a zero exit must also satisfy. A mismatch fails
	// the call with errUtils.ErrExpectationNotMet, and is retried only when Policy.Retry is set.
	Expect *expect.Matcher
}

// ProcessOutput contains captured output, independently of whether it was streamed.
type ProcessOutput struct {
	Stdout, Stderr string
	ExitCode       int
	// PolicyDenied reports that a nested Atmos call exited with errUtils.ExitCodePolicyDenied.
	PolicyDenied bool
}

// RunProcess applies capture, streaming, cancellation and exit-status policy.
// Writers are supplied by the host/binding, retaining its masking and task attribution.
func RunProcess(ctx context.Context, runner process.Runner, call *ProcessCall) (ProcessOutput, error) {
	defer perf.Track(nil, "script.RunProcess")()
	return runProcessWithPolicy(ctx, runner, call)
}

// attempt is the outcome of one run of a process call.
type attempt struct {
	output ProcessOutput
	// retryable reports a normal non-zero exit, which retry conditions may select for a retry.
	retryable bool
	// mismatch reports a zero exit whose output did not satisfy the call's Expect criteria.
	mismatch bool
}

func runProcessOnce(ctx context.Context, runner process.Runner, call *ProcessCall) (attempt, error) {
	if err := runnable(ctx, call); err != nil {
		return attempt{}, err
	}
	streams, err := openProcessStreams(call)
	if err != nil {
		return attempt{}, err
	}
	defer func() { _ = streams.close() }()
	result := runner.Run(ctx, process.TaskSpec{
		Command: call.Argv[0], Args: call.Argv[1:], Dir: call.Dir, Env: ProcessEnvironment(call.Env, nil),
		Streams: streams.spec,
	})
	closeErr := streams.close()
	output := ProcessOutput{Stdout: streams.stdout.String(), Stderr: streams.stderr.String(), ExitCode: result.ExitCode}
	output.PolicyDenied = call.NestedAtmos && normalNonzeroExit(&result) && result.ExitCode == errUtils.ExitCodePolicyDenied
	return finishAttempt(ctx, call, &result, &output, closeErr)
}

// runnable rejects a call that cannot start: the context is done or argv is empty.
func runnable(ctx context.Context, call *ProcessCall) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(call.Argv) == 0 {
		return serviceFailure(errUtils.ErrScriptInvalidArgument, nil, "argv must not be empty")
	}
	return nil
}

// finishAttempt applies the exit-status policy, then reports a stdout file that was not written
// completely, and finally checks the output of a zero exit against the Expect criteria.
func finishAttempt(ctx context.Context, call *ProcessCall, result *process.Result, output *ProcessOutput, closeErr error) (attempt, error) {
	check := call.Check && (!call.AllowPlanChanges || result.ExitCode != 2)
	outcome := attempt{output: *output, retryable: normalNonzeroExit(result)}
	if err := checkProcessResult(ctx, call, result, output, check); err != nil {
		return outcome, err
	}
	if closeErr != nil {
		return outcome, closeErr
	}
	if !result.Success() {
		return outcome, nil
	}
	if err := expectationFailure(call, output); err != nil {
		outcome.mismatch = true
		return outcome, err
	}
	return outcome, nil
}

// processStreams holds the standard streams of one attempt and the files opened for it.
type processStreams struct {
	spec           process.Streams
	stdout, stderr bytes.Buffer
	stdin          *os.File
	output         *outputFile
}

// openProcessStreams connects a call's output to the capture buffers and, when streaming, to the
// call's writers, and its stdin and stdout to its replayable input or files.
func openProcessStreams(call *ProcessCall) (*processStreams, error) {
	if call.Stdin != nil && call.StdinFile != "" {
		return nil, serviceFailure(errUtils.ErrScriptInvalidArgument, nil, "stdin and stdin_file are mutually exclusive")
	}
	streams := &processStreams{}
	var out, diagnostic io.Writer = &streams.stdout, &streams.stderr
	if call.Stream && call.Stdout != nil {
		out = io.MultiWriter(out, call.Stdout)
	}
	if call.Stream && call.Stderr != nil {
		diagnostic = io.MultiWriter(diagnostic, call.Stderr)
	}
	streams.spec = process.Streams{Stdout: out, Stderr: diagnostic}
	if call.Stdin != nil {
		streams.spec.Stdin = strings.NewReader(*call.Stdin)
	}
	if err := streams.openFiles(call); err != nil {
		_ = streams.close()
		return nil, err
	}
	return streams, nil
}

// openFiles connects stdin to StdinFile and stdout to StdoutFile, when they are set.
func (p *processStreams) openFiles(call *ProcessCall) error {
	if err := p.openInput(call); err != nil {
		return err
	}
	return p.openOutput(call)
}

// openInput connects stdin to StdinFile, when it is set.
func (p *processStreams) openInput(call *ProcessCall) error {
	if call.StdinFile != "" {
		file, err := openInputFile(call.StdinFile)
		if err != nil {
			return err
		}
		p.stdin, p.spec.Stdin = file, file
	}
	return nil
}

// openOutput connects stdout to StdoutFile, when it is set. Opening it truncates the file, so a
// caller that can still reject the call checks everything else first.
func (p *processStreams) openOutput(call *ProcessCall) error {
	if call.StdoutFile != nil {
		file, err := openOutputFile(call.StdoutFile)
		if err != nil {
			return err
		}
		p.output, p.spec.Stdout = file, file.file
	}
	return nil
}

// close releases the files of an attempt. It is safe to call more than once; the first call
// reports whether the stdout file was written and closed completely.
func (p *processStreams) close() error {
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.output == nil {
		return nil
	}
	err := p.output.close()
	p.output = nil
	return err
}

// expectationFailure checks the output of a zero exit against the call's Expect criteria. Output
// that was not shown to the user is attached, as a failed exit attaches its stderr.
func expectationFailure(call *ProcessCall, output *ProcessOutput) error {
	if call.Expect == nil {
		return nil
	}
	cause := call.Expect.Check(output.Stdout, output.Stderr)
	if cause == nil {
		return nil
	}
	command := call.Argv[0]
	if call.Label != "" {
		command = call.Label
	}
	var details []string
	for _, stream := range []struct {
		name, text string
		shown      bool
	}{{"stdout", output.Stdout, call.Stream && call.Stdout != nil}, {"stderr", output.Stderr, call.stderrShown()}} {
		if tail := lastLines(stream.text, maxStderrLines); tail != "" && !stream.shown {
			details = append(details, fmt.Sprintf("Last lines of %s from `%s`:\n%s", stream.name, command, "```text\n"+tail+"\n```"))
		}
	}
	if len(details) > 0 {
		cause = withExplanations(cause, details)
	}
	return serviceFailure(errUtils.ErrScriptProcessFailed, cause, "%s: %s", command, errUtils.ErrExpectationNotMet)
}

// withExplanations returns a copy of a builder error whose explanations are extended by more,
// joined into one explanation so the formatter shows each line once.
func withExplanations(err error, more []string) error {
	builder := errUtils.Build(errUtils.ErrExpectationNotMet).
		WithExplanation(strings.Join(append(errUtils.AllDetails(err), more...), "\n\n"))
	for _, hint := range errUtils.AllHints(err) {
		builder.WithHint(hint)
	}
	return builder.Err()
}

// stderrShown reports whether stderr reached the user as it was produced. A failure then must not
// repeat its tail, which would print the same lines twice.
func (c *ProcessCall) stderrShown() bool {
	return c.Stream && c.Stderr != nil
}

// ProcessEnvironment copies inherited values and applies per-call overrides in
// stable order. Every duplicate inherited key is removed before its override.
func ProcessEnvironment(base []string, values map[string]string) []string {
	defer perf.Track(nil, "script.ProcessEnvironment")()

	return EditProcessEnvironment(base, values, nil)
}

// EditProcessEnvironment copies inherited values, removes every occurrence of each unset key,
// and then applies per-call overrides in stable order. On Windows, where environment variable
// names are case-insensitive, an unset key removes inherited entries in any case.
func EditProcessEnvironment(base []string, values map[string]string, unset []string) []string {
	defer perf.Track(nil, "script.EditProcessEnvironment")()

	env := append([]string{}, base...)
	for _, key := range unset {
		env = slices.DeleteFunc(env, func(entry string) bool {
			name, _, ok := strings.Cut(entry, "=")
			return ok && (name == key || (runtime.GOOS == "windows" && strings.EqualFold(name, key)))
		})
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		// Inherited layers may contain the same key more than once. Remove every
		// occurrence so the per-call value wins for both lookup and subprocesses.
		env = slices.DeleteFunc(env, func(entry string) bool {
			return strings.HasPrefix(entry, key+"=")
		})
		env = append(env, key+"="+values[key])
	}
	return env
}

// Upper limit of captured stderr lines echoed into process failure explanations.
const maxStderrLines = 20

func checkProcessResult(ctx context.Context, call *ProcessCall, result *process.Result, output *ProcessOutput, check bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Success() || (!check && normalNonzeroExit(result)) {
		return nil
	}
	return processFailure(call, result, output)
}

// processFailure describes a failed subprocess: a start failure never reads as an exit code.
// The tail of stderr is attached only when the user has not already seen it, that is when the
// output was captured instead of streamed. A policy denial of a nested Atmos call is named as
// such and keeps its exit code, so the parent process exits with errUtils.ExitCodePolicyDenied too.
func processFailure(call *ProcessCall, result *process.Result, output *ProcessOutput) error {
	command := call.Argv[0]
	if call.Label != "" {
		command = call.Label
	}
	cause := result.Err
	if cause == nil {
		cause = errUtils.ErrProcessWaitFailed
	}
	if !result.Started && result.ExitCode < 0 {
		reason := strings.TrimPrefix(cause.Error(), errUtils.ErrProcessStartFailed.Error()+": ")
		return serviceFailure(errUtils.ErrScriptProcessFailed, cause, "failed to start %s: %s", command, reason)
	}
	err := serviceFailure(errUtils.ErrScriptProcessFailed, cause, "%s", exitMessage(command, result, output.PolicyDenied))
	if tail := lastLines(output.Stderr, maxStderrLines); tail != "" && !call.stderrShown() {
		err = withProcessDetail(err, fmt.Sprintf("Last lines of stderr from `%s`:\n%s", command, "```text\n"+tail+"\n```"))
	}
	if output.PolicyDenied {
		return errUtils.WithExitCode(err, errUtils.ExitCodePolicyDenied)
	}
	return err
}

// exitMessage reads "<command> exited with code N", or names the policy denial.
func exitMessage(command string, result *process.Result, denied bool) string {
	message := fmt.Sprintf("%s exited with code %d", command, result.ExitCode)
	if denied {
		message = deniedMessage(command, result.ExitCode)
	}
	if result.Signaled && result.Signal != "" {
		message += fmt.Sprintf(" (signal: %s)", result.Signal)
	}
	return message
}

// deniedMessage reports a nested Atmos command that a policy denied.
func deniedMessage(command string, exitCode int) string {
	return fmt.Sprintf("a policy denied %s (exit code %d)", command, exitCode)
}

// AtmosLabel names a nested Atmos invocation by its readable command line.
func AtmosLabel(args []string) string {
	defer perf.Track(nil, "script.AtmosLabel")()

	return strings.TrimSpace("atmos " + strings.Join(args, " "))
}

// NestedAtmosFailure describes a nested Atmos call, started outside RunProcess, that exited with a
// non-zero code. The message names the command and the code and, for errUtils.ExitCodePolicyDenied,
// says a policy denied it; that code is also the exit code of the returned error. The cause stays
// reachable through errors.Is and errors.As, so existing exit-code lookups keep working. The
// caller's output was streamed to the user, so no stderr tail is attached.
func NestedAtmosFailure(args []string, exitCode int, cause error) error {
	defer perf.Track(nil, "script.NestedAtmosFailure")()

	label := AtmosLabel(args)
	message := fmt.Sprintf("%s exited with code %d", label, exitCode)
	denied := exitCode == errUtils.ExitCodePolicyDenied
	if denied {
		message = deniedMessage(label, exitCode)
	}
	err := cockroach.Mark(serviceFailure(errUtils.ErrScriptProcessFailed, cause, "%s", message), errUtils.ErrNestedAtmosFailed)
	if denied {
		err = errUtils.WithExitCode(err, errUtils.ExitCodePolicyDenied)
	}
	return err
}

// MarkNestedAtmosFailure marks the error of a nested Atmos command, started by a workflow or custom
// command step through the shell executor, whose child exited with a non-zero code. The child reports
// its own failure, including its CI annotation, so the parent must not annotate it again. The error is
// otherwise unchanged: its message, exit code, and errors.As lookups stay the same. Silent exits,
// launch failures, and cancellations carry no child report and are returned as they are.
func MarkNestedAtmosFailure(err error) error {
	defer perf.Track(nil, "script.MarkNestedAtmosFailure")()

	var exitErr errUtils.ExitCodeError
	if !errors.As(err, &exitErr) || exitErr.Silent || exitErr.Code <= 0 {
		return err
	}
	return cockroach.Mark(err, errUtils.ErrNestedAtmosFailed)
}

// lastLines returns at most n trailing non-empty lines of text.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// normalNonzeroExit excludes failures to launch, cancellation, signals and I/O errors.
func normalNonzeroExit(result *process.Result) bool {
	return result.Started && result.ExitCode > 0 && !result.Canceled && !result.Signaled &&
		!errors.Is(result.Err, context.Canceled) && !errors.Is(result.Err, context.DeadlineExceeded) &&
		(result.Err == nil || errors.Is(result.Err, errUtils.ErrProcessWaitFailed))
}
