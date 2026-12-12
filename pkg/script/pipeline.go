package script

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/process"
)

// PipelineCall describes a process pipeline after language-specific argument conversion: the
// stdout of each stage feeds the stdin of the next through an operating-system pipe, so data
// flows between the processes without passing through Atmos memory.
type PipelineCall struct {
	// Stages lists the argv of every stage, first to last. It must not be empty.
	Stages [][]string
	Dir    string
	// Env is explicit and shared by every stage; an empty environment never inherits the Atmos
	// process environment.
	Env []string
	// Check fails the pipeline when any stage exits with a non-zero code. Without it, only a
	// stage that fails to start, is signaled, or is canceled fails the pipeline.
	Check bool
	// Stream forwards stderr of every stage, and stdout of the last stage when it is not written
	// to StdoutFile, to the writers as it is produced. Output is captured either way.
	Stream         bool
	Stdout, Stderr io.Writer
	// StdinFile names a file that becomes the first stage's stdin; empty leaves it disconnected.
	StdinFile string
	// StdoutFile receives the last stage's stdout instead of the capture buffer.
	StdoutFile *OutputFile
	// Timeout bounds the whole pipeline; zero means no limit.
	Timeout time.Duration
}

// PipelineOutput is the outcome of a pipeline.
type PipelineOutput struct {
	// Stdout is the last stage's captured stdout; empty when it was written to a file.
	Stdout string
	// Stderr is the combined stderr of every stage.
	Stderr string
	// ExitCode is the exit code of the last stage that exited with a non-zero code, or 0 when
	// every stage succeeded, as with the shell's pipefail option.
	ExitCode int
	// ExitCodes lists the exit code of every stage, in stage order.
	ExitCodes []int
}

// pipelineFailureKind classifies a failed stage both as a failed process and as a failed stage.
var pipelineFailureKind = errors.Join(errUtils.ErrScriptProcessFailed, errUtils.ErrPipelineStageFailed)

// RunPipeline runs every stage concurrently through runner, each in its own goroutine, under one
// context. When the context is canceled or the timeout expires, the runner stops every stage, and
// RunPipeline returns only after every stage has finished.
func RunPipeline(ctx context.Context, runner process.Runner, call *PipelineCall) (PipelineOutput, error) {
	defer perf.Track(nil, "script.RunPipeline")()

	if err := validatePipeline(call); err != nil {
		return PipelineOutput{}, err
	}
	if call.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, call.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return PipelineOutput{}, err
	}
	ends, err := connectPipeline(call)
	if err != nil {
		return PipelineOutput{}, err
	}
	defer func() { _ = ends.closeAll() }()
	results := make([]process.Result, len(call.Stages))
	var stages sync.WaitGroup
	for i := range call.Stages {
		stages.Go(func() {
			results[i] = runner.Run(ctx, ends.taskSpec(call, i))
			ends.release(i)
		})
	}
	stages.Wait()
	closeErr := ends.closeAll()
	output := ends.collect(results)
	if err := pipelineFailure(ctx, call, results, &output); err != nil {
		return output, err
	}
	return output, closeErr
}

func validatePipeline(call *PipelineCall) error {
	if len(call.Stages) == 0 {
		return serviceFailure(errUtils.ErrScriptInvalidArgument, nil, "a pipeline needs at least one stage")
	}
	for i, argv := range call.Stages {
		if len(argv) == 0 {
			return serviceFailure(errUtils.ErrScriptInvalidArgument, nil, "pipeline stages[%d] must not be empty", i)
		}
	}
	return nil
}

// pipelineEnds holds the streams of every stage and the parent's copies of the files behind them.
type pipelineEnds struct {
	stdin  []io.Reader
	stdout []io.Writer
	// owned lists, per stage, the parent's copies of the pipe ends that stage uses: the read end
	// of its stdin and the write end of its stdout. Each is closed once the stage finishes, so the
	// next stage reads EOF and the previous one gets EPIPE instead of blocking when a reader exits.
	owned      [][]*os.File
	input      *os.File
	output     *outputFile
	captured   bytes.Buffer
	stderr     lockedWriter
	diagnostic bytes.Buffer
}

// connectPipeline opens the input and output files and one pipe between every pair of stages.
func connectPipeline(call *PipelineCall) (*pipelineEnds, error) {
	n := len(call.Stages)
	ends := &pipelineEnds{stdin: make([]io.Reader, n), stdout: make([]io.Writer, n), owned: make([][]*os.File, n)}
	var diagnostic io.Writer = &ends.diagnostic
	if call.Stream && call.Stderr != nil {
		diagnostic = io.MultiWriter(diagnostic, call.Stderr)
	}
	ends.stderr.w = diagnostic
	if err := ends.connectFiles(call); err != nil {
		_ = ends.closeAll()
		return nil, err
	}
	for i := 0; i < n-1; i++ {
		reader, writer, err := os.Pipe()
		if err != nil {
			_ = ends.closeAll()
			return nil, serviceFailure(errUtils.ErrScriptProcessFailed, err, "cannot create a pipe for pipeline stages[%d]: %s", i+1, err)
		}
		ends.stdout[i], ends.stdin[i+1] = writer, reader
		ends.owned[i] = append(ends.owned[i], writer)
		ends.owned[i+1] = append(ends.owned[i+1], reader)
	}
	return ends, nil
}

// connectFiles attaches the first stage's stdin and the last stage's stdout.
func (p *pipelineEnds) connectFiles(call *PipelineCall) error {
	last := len(call.Stages) - 1
	if call.StdinFile != "" {
		file, err := openInputFile(call.StdinFile)
		if err != nil {
			return err
		}
		p.input, p.stdin[0] = file, file
	}
	if call.StdoutFile != nil {
		file, err := openOutputFile(call.StdoutFile)
		if err != nil {
			return err
		}
		p.output, p.stdout[last] = file, file.file
		return nil
	}
	p.stdout[last] = &p.captured
	if call.Stream && call.Stdout != nil {
		p.stdout[last] = io.MultiWriter(&p.captured, call.Stdout)
	}
	return nil
}

func (p *pipelineEnds) taskSpec(call *PipelineCall, i int) process.TaskSpec {
	argv := call.Stages[i]
	return process.TaskSpec{
		Command: argv[0], Args: argv[1:], Dir: call.Dir, Env: ProcessEnvironment(call.Env, nil),
		Streams: process.Streams{Stdin: p.stdin[i], Stdout: p.stdout[i], Stderr: &p.stderr},
	}
}

// release closes the parent's copies of the pipe ends stage i used. Only the goroutine of stage
// i calls it, before the pipeline waits for all stages, so it needs no lock.
func (p *pipelineEnds) release(i int) {
	for _, file := range p.owned[i] {
		_ = file.Close()
	}
	p.owned[i] = nil
}

// closeAll closes every file that is still open. It is safe to call more than once; it reports
// whether the stdout file was written and closed completely.
func (p *pipelineEnds) closeAll() error {
	for i := range p.owned {
		p.release(i)
	}
	if p.input != nil {
		_ = p.input.Close()
		p.input = nil
	}
	if p.output == nil {
		return nil
	}
	err := p.output.close()
	p.output = nil
	return err
}

func (p *pipelineEnds) collect(results []process.Result) PipelineOutput {
	output := PipelineOutput{Stdout: p.captured.String(), Stderr: p.diagnostic.String(), ExitCodes: make([]int, len(results))}
	for i := range results {
		output.ExitCodes[i] = results[i].ExitCode
		if results[i].ExitCode != 0 {
			output.ExitCode = results[i].ExitCode
		}
	}
	return output
}

// pipelineFailure describes every stage that failed, naming its index and command. The tail of
// the combined stderr is attached only when it was captured instead of streamed.
func pipelineFailure(ctx context.Context, call *PipelineCall, results []process.Result, output *PipelineOutput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	failures, causes := failedStages(call, results)
	if len(failures) == 0 {
		return nil
	}
	err := serviceFailure(pipelineFailureKind, errors.Join(causes...), "pipeline %s", strings.Join(failures, "; "))
	if tail := lastLines(output.Stderr, maxStderrLines); tail != "" && (!call.Stream || call.Stderr == nil) {
		err = withProcessDetail(err, "Last lines of stderr from the pipeline:\n```text\n"+tail+"\n```")
	}
	return err
}

// failedStages describes the stages that failed and collects their errors. Without Check, a
// normal non-zero exit is accepted; a start failure, signal, or cancellation never is.
func failedStages(call *PipelineCall, results []process.Result) ([]string, []error) {
	var failures []string
	var causes []error
	for i := range results {
		result := &results[i]
		if result.Success() || (!call.Check && normalNonzeroExit(result)) {
			continue
		}
		failures = append(failures, stageFailure(i, call.Stages[i][0], result))
		if result.Err != nil {
			causes = append(causes, result.Err)
		}
	}
	return failures, causes
}

// stageFailure reads "stages[i] (command) exited with code N", or names a start failure.
func stageFailure(i int, command string, result *process.Result) string {
	name := fmt.Sprintf("stages[%d] (%s)", i, command)
	if !result.Started && result.ExitCode < 0 {
		cause := result.Err
		if cause == nil {
			cause = errUtils.ErrProcessStartFailed
		}
		return fmt.Sprintf("%s failed to start: %s", name, strings.TrimPrefix(cause.Error(), errUtils.ErrProcessStartFailed.Error()+": "))
	}
	return exitMessage(name, result, false)
}

// lockedWriter serializes writes from the stages that share one stderr destination.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write forwards p to the destination while holding the lock.
func (l *lockedWriter) Write(p []byte) (int, error) {
	defer perf.Track(nil, "script.lockedWriter.Write")()

	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
