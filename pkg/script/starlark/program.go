package starlark

import (
	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/script/dialect"
)

func compileAutomation(filename, source string, globals starlark.StringDict) (*starlark.Program, error) {
	return dialect.Compile(fileOptions, filename, source, globals)
}

func execAutomation(thread *starlark.Thread, filename, source string, globals starlark.StringDict) (starlark.StringDict, error) {
	program, err := compileAutomation(filename, source, globals)
	if err != nil {
		return nil, err
	}
	result, err := program.Init(thread, globals)
	// Match ExecFileOptions, including freezing partially evaluated globals on error.
	result.Freeze()
	return result, err
}
