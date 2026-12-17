package starlark

import (
	"strings"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/expect"
	"github.com/cloudposse/atmos/pkg/schema"
)

// backgroundHint explains what bounds and stops a background process instead of the rejected
// foreground arguments.
const backgroundHint = "Bound readiness with handle.wait_ready(timeout=...), stop the process with handle.cancel(), or drop background=True."

// validateBackground rejects arguments that cannot apply to the call: ready= needs background=True,
// and a background process runs until it is cancelled, so the arguments that describe a command
// that finishes (timeout, retry, expect) or that take over the terminal (the viewport) are refused.
func (a *execArgs) validateBackground() error {
	if !a.background {
		if a.ready != starlark.None {
			return withHint(invalidArg("ready requires background=True"), `Start the process with exec.run(argv, background=True, ready="pattern").`)
		}
		return nil
	}
	switch {
	case a.timeout != "":
		return withHint(invalidArg("timeout cannot be combined with background=True; a background process runs until it is cancelled"), backgroundHint)
	case a.retry != starlark.None:
		return withHint(invalidArg("retry cannot be combined with background=True"), backgroundHint)
	case a.expect != starlark.None:
		return withHint(invalidArg("expect cannot be combined with background=True"), `Use ready= to wait for output, e.g. ready="Forwarding from".`)
	case a.opts.output == outputViewportMode:
		return withHint(invalidArg("output=%q cannot be combined with background=True", outputViewportMode), `Use output="stream" or output="capture".`)
	}
	return nil
}

// processReady converts ready= into a readiness check. A string is one pattern matched against
// the combined output; a dictionary maps stdout, stderr, and output to a pattern or a list of
// patterns, the command-output shape of expect=. It returns nil for None. Stdout is not seen when
// it goes to stdout_file, so a check that reads stdout is rejected then.
func processReady(value starlark.Value, stdoutToFile bool) (*expect.Matcher, error) {
	if value == starlark.None {
		return nil, nil
	}
	criteria, err := readyCriteria(value)
	if err != nil {
		return nil, err
	}
	if stdoutToFile && (len(criteria.Stdout) > 0 || len(criteria.Output) > 0) {
		return nil, withHint(invalidArg("a ready check on stdout or output cannot be combined with stdout_file, which leaves stdout unseen"),
			`Match stderr with ready={"stderr": [...]}, or remove stdout_file.`)
	}
	matcher, err := expect.Compile(criteria)
	if err != nil {
		return nil, failWith(errUtils.ErrStarlarkInvalidArgument, err, "invalid ready: %s", err)
	}
	if matcher == nil {
		return nil, invalidArg("ready must list at least one pattern")
	}
	return matcher, nil
}

// readyCriteria reads ready= as a pattern string or a dictionary of streams to patterns.
func readyCriteria(value starlark.Value) (*schema.Expect, error) {
	criteria := &schema.Expect{}
	switch v := value.(type) {
	case starlark.String:
		criteria.Output = []string{string(v)}
	case *starlark.Dict:
		if err := readyDict(v, criteria); err != nil {
			return nil, err
		}
	default:
		return nil, withHint(invalidArg("ready must be a string or a dictionary, got %s", value.Type()),
			`Pass a pattern, e.g. ready="Forwarding from", or patterns per stream, e.g. ready={"stderr": ["listening"]}.`)
	}
	return criteria, nil
}

// readyDict reads a ready= dictionary into criteria.
func readyDict(d *starlark.Dict, criteria *schema.Expect) error {
	targets := map[string]*[]string{"stdout": &criteria.Stdout, "stderr": &criteria.Stderr, "output": &criteria.Output}
	for _, item := range d.Items() {
		key, _ := starlark.AsString(item[0])
		target, ok := targets[key]
		if !ok {
			return withDetail(fail(errUtils.ErrStarlarkInvalidArgument, "unknown ready field %s", item[0].String()),
				"Valid ready fields: "+strings.Join(processExpectFields, ", ")+".")
		}
		patterns, err := readyPatterns(key, item[1])
		if err != nil {
			return err
		}
		*target = patterns
	}
	return nil
}

// readyPatterns reads one stream's pattern or list of patterns.
func readyPatterns(field string, value starlark.Value) ([]string, error) {
	if pattern, ok := starlark.AsString(value); ok {
		return []string{pattern}, nil
	}
	values, err := sequence(value)
	if err != nil {
		return nil, invalidArg("ready.%s must be a string or a list of strings, got %s", field, value.Type())
	}
	patterns := make([]string, len(values))
	for i, item := range values {
		pattern, ok := starlark.AsString(item)
		if !ok {
			return nil, invalidArg("ready.%s[%d] must be a string, got %s", field, i, item.Type())
		}
		patterns[i] = pattern
	}
	return patterns, nil
}
