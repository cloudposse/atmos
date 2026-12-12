package starlark

import (
	"slices"
	"strings"

	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/schema"
)

// expectPatternHint explains the shape of an expect field.
const expectPatternHint = "Each expect field is a pattern or a list of patterns."

// processExpectFields lists the expect keys that a command's output can satisfy.
var processExpectFields = []string{"stdout", "stderr", "output"}

// httpExpectFields are the expect keys that only an HTTP response can satisfy. They are reported
// as unsupported for a command, instead of as unknown, whatever their value: None or an empty list
// would otherwise decode to no criteria and run the command with no expectation at all.
var httpExpectFields = []string{"status", "response"}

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
// or output becomes a one-element list, matching the step `expect:` shorthand. Each key and
// pattern entry is checked here, before JSON encoding: an unknown key is rejected with the valid
// fields rather than relying on the decoder's strictness, an HTTP-only key is rejected as
// unsupported whatever its value, and the YAML decode would drop a None
// entry (silently removing the check) and coerce a number to a pattern string.
func wrapSinglePatterns(dict *starlark.Dict) (*starlark.Dict, error) {
	normalized := starlark.NewDict(dict.Len())
	for _, item := range dict.Items() {
		key, value := item[0], item[1]
		name, isString := key.(starlark.String)
		if isString && slices.Contains(httpExpectFields, string(name)) {
			return nil, unsupportedExpectField(string(name))
		}
		if !isString || !isProcessExpectField(string(name)) {
			return nil, unknownExpectField(key)
		}
		patterns, err := expectPatterns(string(name), value)
		if err != nil {
			return nil, err
		}
		if err := normalized.SetKey(key, patterns); err != nil {
			return nil, err
		}
	}
	return normalized, nil
}

// expectPatterns returns one field's patterns as a list, accepting a single pattern string or a
// list or tuple of pattern strings. Any other value, or entry, is rejected by key and index.
func expectPatterns(field string, value starlark.Value) (*starlark.List, error) {
	if pattern, single := value.(starlark.String); single {
		return starlark.NewList([]starlark.Value{pattern}), nil
	}
	values, err := sequence(value)
	if err != nil {
		return nil, withHint(invalidArg("invalid expect: expect.%s must be a string or a list of strings, got %s", field, value.Type()), expectPatternHint)
	}
	for i, entry := range values {
		if _, ok := entry.(starlark.String); !ok {
			return nil, withHint(invalidArg("invalid expect: expect.%s[%d] must be a string, got %s", field, i, entry.Type()), expectPatternHint)
		}
	}
	return starlark.NewList(values), nil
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
			return unknownExpectField(starlark.String(field))
		}
	}
	return withHint(failWith(errUtils.ErrStarlarkInvalidArgument, err, "invalid expect: %s", err), expectPatternHint)
}

// unsupportedExpectField rejects an HTTP-only expect key, which a command cannot satisfy.
func unsupportedExpectField(field string) error {
	return withHint(failWith(errUtils.ErrStarlarkInvalidArgument, errUtils.ErrExpectFieldUnsupported,
		"invalid expect: expect.%s applies to HTTP responses; commands support expect.stdout, expect.stderr, and expect.output", field),
		"Use expect.output to match what the command prints.")
}

// unknownExpectField names an expect key exec.run does not accept and lists the valid ones.
func unknownExpectField(key starlark.Value) error {
	return withDetail(fail(errUtils.ErrStarlarkInvalidArgument, "unknown expect field %s", key.String()),
		"Valid expect fields: "+strings.Join(processExpectFields, ", ")+".")
}
