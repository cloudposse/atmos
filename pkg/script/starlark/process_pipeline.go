package starlark

import (
	"io"
	"path/filepath"
	"strings"

	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/script"
)

// pipelineArgs are the arguments of exec.pipeline, before conversion. A pipeline takes no retry or
// expect: one that writes a file is not safe to repeat.
type pipelineArgs struct {
	stages  starlark.Value
	env     *starlark.Dict
	dir     string
	opts    runOptions
	timeout string
	files   processFileArgs
}

func (a *pipelineArgs) unpack(b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) error {
	return starlark.UnpackArgs(b.Name(), args, kwargs, "stages", &a.stages, "working_directory?", &a.dir, "env?", &a.env,
		"output?", &a.opts.output, "check?", &a.opts.check, "timeout?", &a.timeout,
		"stdout_file?", &a.files.stdout, "stdin_file?", &a.files.stdin, "mode?", &a.files.mode)
}

// pipeline implements exec.pipeline: it runs stages connected by operating-system pipes, so the
// stdout of each stage feeds the next without passing through Atmos memory, and returns the last
// stage's stdout, the combined stderr, and every exit code.
func (s *session) pipeline(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	scope := s.executionScope(thread)
	a := pipelineArgs{dir: scope.dir, opts: newRunOptions(), files: newProcessFileArgs()}
	if err := a.unpack(b, args, kwargs); err != nil {
		return nil, err
	}
	call, err := s.pipelineCall(thread, &a, scope)
	if err != nil {
		return nil, err
	}
	label := pipelineLabel(call.Stages)
	var output script.PipelineOutput
	err = s.withProcessOutput(thread, a.opts.viewport(), label, func(stdout, stderr io.Writer) error {
		call.Stdout, call.Stderr = stdout, stderr
		var runErr error
		output, runErr = script.RunPipeline(threadContext(thread), s.engine.runner, call)
		return runErr
	})
	if err != nil {
		return nil, classifyProcessError(thread, err, call.Timeout, b.Name(), "pipeline "+label)
	}
	return newPipelineResult(output), nil
}

// pipelineCall converts and validates the arguments of exec.pipeline.
func (s *session) pipelineCall(thread *starlark.Thread, a *pipelineArgs, scope processScope) (*script.PipelineCall, error) {
	stages, err := pipelineStages(a.stages)
	if err != nil {
		return nil, err
	}
	policy, err := s.processPolicy(thread, a.timeout, starlark.None)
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
	files, err := s.processFiles(thread, &a.files)
	if err != nil {
		return nil, err
	}
	dir := a.dir
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(scope.dir, dir)
	}
	return &script.PipelineCall{
		Stages: stages, Dir: dir, Env: s.childEnvironment(env, stream), Check: a.opts.check, Stream: stream,
		StdinFile: files.stdin, StdoutFile: files.stdout, Timeout: policy.Timeout,
	}, nil
}

// pipelineStages converts a non-empty list of argv lists.
func pipelineStages(value starlark.Value) ([][]string, error) {
	if _, isString := value.(starlark.String); isString {
		return nil, withHint(invalidArg("stages must be a list of argv lists, got a string"), `Pass one list per stage, e.g. exec.pipeline([["pg_dumpall"], ["gzip", "-9"]]).`)
	}
	values, err := sequence(value)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, invalidArg("stages must not be empty")
	}
	stages := make([][]string, len(values))
	for i, stage := range values {
		if _, isString := stage.(starlark.String); isString {
			return nil, invalidArg("stages[%d] must be a list of strings, got a string", i)
		}
		items, err := sequence(stage)
		if err != nil {
			return nil, invalidArg("stages[%d] must be a list of strings, got %s", i, stage.Type())
		}
		if len(items) == 0 {
			return nil, invalidArg("stages[%d] must not be empty", i)
		}
		argv := make([]string, len(items))
		for j, item := range items {
			str, ok := starlark.AsString(item)
			if !ok {
				return nil, invalidArg("stages[%d][%d] must be a string", i, j)
			}
			argv[j] = str
		}
		stages[i] = argv
	}
	return stages, nil
}

// pipelineLabel names a pipeline the way a shell writes it.
func pipelineLabel(stages [][]string) string {
	parts := make([]string, len(stages))
	for i, argv := range stages {
		parts[i] = strings.Join(argv, " ")
	}
	return strings.Join(parts, " | ")
}
