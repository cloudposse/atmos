package starlark

import (
	"os"

	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/script"
)

// processFileArgs are the stdout_file, stdin_file, and mode arguments shared by exec.run and
// exec.pipeline, before conversion.
type processFileArgs struct {
	stdout, stdin string
	mode          starlark.Value
}

func newProcessFileArgs() processFileArgs { return processFileArgs{mode: starlark.None} }

// processFiles are converted file arguments: stdout is nil and stdin is empty when not requested.
type processFiles struct {
	stdout *script.OutputFile
	stdin  string
}

// processFiles resolves file arguments like fs paths and validates mode, which has the meaning of
// fs.write_file's mode and applies only to stdout_file.
func (s *session) processFiles(thread *starlark.Thread, a *processFileArgs) (processFiles, error) {
	var files processFiles
	mode := int64(defaultWriteMode)
	if a.mode != starlark.None {
		if a.stdout == "" {
			return files, invalidArg("mode applies to stdout_file; set stdout_file or remove mode")
		}
		requested, ok := fileMode(a.mode)
		if !ok {
			return files, invalidArg("mode must be an integer between 0o000 and 0o777")
		}
		mode = requested
	}
	if a.stdout != "" {
		files.stdout = &script.OutputFile{Path: s.filesystemPath(thread, a.stdout), Mode: os.FileMode(mode)}
	}
	if a.stdin != "" {
		files.stdin = s.filesystemPath(thread, a.stdin)
	}
	return files, nil
}

// fileMode reads a permission between 0o000 and 0o777.
func fileMode(value starlark.Value) (int64, bool) {
	number, ok := value.(starlark.Int)
	if !ok {
		return 0, false
	}
	mode, exact := number.Int64()
	return mode, exact && mode >= 0 && mode <= maxWriteMode
}
