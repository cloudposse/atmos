package starlark

import (
	"strings"

	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/schema"
)

// processExpectFields lists the expect keys that a command's output can satisfy.
var processExpectFields = []string{"stdout", "stderr", "output"}

// processExpect parses exec.run's expect dictionary into schema.Expect, strictly, and compiles it.
// It returns nil when expect is None or declares no criteria. Stdout is not captured when it is
// written to stdout_file, so criteria that read stdout are rejected then.
func processExpect(thread *starlark.Thread, value starlark.Value, stdoutToFile bool) (*expect.Matcher, error) {
	if value == starlark.None {
		return nil, nil
	}
	dict, ok := value.(*starlark.Dict)
	if !ok {
		return nil, withHint(invalidArg("expect must be a dictionary, got %s", value.Type()), `Pass patterns per stream, e.g. expect={"output": ["/^ready$/"]}.`)
	}
	normalized, err := wrapSinglePatterns(dict)
	if err != nil {
		return nil, err
	}
	encoded, err := starlark.Call(thread, starjson.Module.Members["encode"], starlark.Tuple{normalized}, nil)
	if err != nil {
		return nil, err
	}
	var criteria schema.Expect
	decoder := yaml.NewDecoder(strings.NewReader(string(encoded.(starlark.String))))
	decoder.KnownFields(true)
	if err := decoder.Decode(&criteria); err != nil {
		return nil, expectDecodeError(err)
	}
	if stdoutToFile && (len(criteria.Stdout) > 0 || len(criteria.Output) > 0) {
		return nil, withHint(invalidArg("expect.stdout and expect.output cannot be combined with stdout_file, which leaves stdout uncaptured"),
			"Match stderr with expect.stderr, or check the file after the command finishes.")
	}
	matcher, err := expect.Compile(&criteria)
	if err != nil {
		return nil, failWith(errUtils.ErrStarlarkInvalidArgument, err, "invalid expect: %s", err)
	}
	return matcher, nil
}

// wrapSinglePatterns returns a copy of expect where a single pattern string for stdout, stderr,
// or output becomes a one-element list, matching the step `expect:` shorthand.
func wrapSinglePatterns(dict *starlark.Dict) (*starlark.Dict, error) {
	normalized := starlark.NewDict(dict.Len())
	for _, item := range dict.Items() {
		key, value := item[0], item[1]
		if name, isString := key.(starlark.String); isString && isProcessExpectField(string(name)) {
			if pattern, single := value.(starlark.String); single {
				value = starlark.NewList([]starlark.Value{pattern})
			}
		}
		if err := normalized.SetKey(key, value); err != nil {
			return nil, err
		}
	}
	return normalized, nil
}

func isProcessExpectField(name string) bool {
	for _, field := range processExpectFields {
		if name == field {
			return true
		}
	}
	return false
}

// expectDecodeError names an unknown expect key and lists the valid ones, without leaking the Go
// type name of the strict decoder's message.
func expectDecodeError(err error) error {
	if _, rest, ok := strings.Cut(err.Error(), "field "); ok {
		if field, tail, ok := strings.Cut(rest, " not found in type "); ok && strings.HasPrefix(tail, "schema.Expect") {
			return withDetail(fail(errUtils.ErrStarlarkInvalidArgument, "unknown expect field %q", field),
				"Valid expect fields: "+strings.Join(processExpectFields, ", ")+".")
		}
	}
	return withHint(failWith(errUtils.ErrStarlarkInvalidArgument, err, "invalid expect: %s", err), "Each expect field is a pattern or a list of patterns.")
}
