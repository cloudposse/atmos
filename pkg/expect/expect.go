// Package expect evaluates the command-output success criteria of `expect:` (schema.Expect). A
// shell step, exec.run, and a background process's readiness check share it, so a pattern means
// the same thing everywhere. HTTP criteria (status and response) are evaluated by the http step.
package expect

import (
	"fmt"
	"regexp"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Stream names the output a pattern list applies to.
type Stream string

const (
	// StreamStdout matches the command's standard output.
	StreamStdout Stream = "stdout"
	// StreamStderr matches the command's standard error.
	StreamStderr Stream = "stderr"
	// StreamOutput matches stdout followed by stderr.
	StreamOutput Stream = "output"
)

// Matcher holds compiled command-output criteria. A nil Matcher accepts every output.
type Matcher struct {
	rules []rule
}

type rule struct {
	stream   Stream
	patterns []*regexp.Regexp
	sources  []string
}

// Compile compiles the command-output criteria of e. It returns nil, nil when e declares none.
// HTTP-only fields (status, response) are rejected with errUtils.ErrExpectFieldUnsupported, and
// an invalid pattern with errUtils.ErrExpectInvalidPattern. Patterns compile in multiline mode, so
// ^ and $ anchor at line boundaries.
func Compile(e *schema.Expect) (*Matcher, error) {
	defer perf.Track(nil, "expect.Compile")()

	if e == nil {
		return nil, nil
	}
	if e.HasHTTPCriteria() {
		field := "status"
		if len(e.Status) == 0 {
			field = "response"
		}
		return nil, errUtils.Build(errUtils.ErrExpectFieldUnsupported).
			WithExplanationf("`expect.%s` applies to HTTP responses; commands support `expect.stdout`, `expect.stderr`, and `expect.output`.", field).
			WithContext("field", field).
			WithHint("Use `expect.output` to match what the command prints").
			Err()
	}
	m := &Matcher{}
	for _, spec := range []struct {
		stream   Stream
		patterns []string
	}{{StreamStdout, e.Stdout}, {StreamStderr, e.Stderr}, {StreamOutput, e.Output}} {
		compiled, err := compilePatterns(spec.stream, spec.patterns)
		if err != nil {
			return nil, err
		}
		if len(compiled) > 0 {
			m.rules = append(m.rules, rule{stream: spec.stream, patterns: compiled, sources: spec.patterns})
		}
	}
	if len(m.rules) == 0 {
		return nil, nil
	}
	return m, nil
}

// CompileOutputPattern compiles one pattern matched against combined output, the short form a
// readiness check accepts (for example ready="Forwarding from").
func CompileOutputPattern(pattern string) (*Matcher, error) {
	defer perf.Track(nil, "expect.CompileOutputPattern")()

	return Compile(&schema.Expect{Output: []string{pattern}})
}

func compilePatterns(stream Stream, patterns []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, raw := range patterns {
		source := stripSlashes(raw)
		if source == "" || strings.TrimSpace(raw) == "" {
			return nil, errUtils.Build(errUtils.ErrExpectInvalidPattern).
				WithExplanationf("`expect.%s` contains an empty pattern.", stream).
				WithHint("Remove the empty entry, or write the text the command must print").
				Err()
		}
		re, err := regexp.Compile("(?m)" + source)
		if err != nil {
			return nil, errUtils.Build(errUtils.ErrExpectInvalidPattern).
				WithCause(err).
				WithExplanationf("`expect.%s` pattern %q is not a valid regular expression.", stream, raw).
				WithContext("pattern", raw).
				WithHint("Patterns use Go regular expression syntax, optionally written /like this/").
				Err()
		}
		compiled = append(compiled, re)
	}
	return compiled, nil
}

// stripSlashes removes outer line terminators (such as the trailing newline of a YAML block
// scalar) and then a surrounding pair of `/`, so `/^ready$/` and `^ready$` are the same. Spaces
// and tabs are kept: they are literal parts of the pattern in both forms.
func stripSlashes(pattern string) string {
	pattern = strings.Trim(pattern, "\r\n")
	if len(pattern) >= 2 && strings.HasPrefix(pattern, "/") && strings.HasSuffix(pattern, "/") {
		return pattern[1 : len(pattern)-1]
	}
	return pattern
}

// Matches reports whether stdout and stderr satisfy every rule.
func (m *Matcher) Matches(stdout, stderr string) bool {
	defer perf.Track(nil, "expect.Matcher.Matches")()

	return m.firstFailure(stdout, stderr) == nil
}

// Check returns nil when stdout and stderr satisfy every rule, and otherwise an error wrapping
// errUtils.ErrExpectationNotMet that names the stream and its patterns. The output itself is not
// included, because it may hold secrets; callers attach it where it is already masked.
func (m *Matcher) Check(stdout, stderr string) error {
	defer perf.Track(nil, "expect.Matcher.Check")()

	failed := m.firstFailure(stdout, stderr)
	if failed == nil {
		return nil
	}
	return errUtils.Build(errUtils.ErrExpectationNotMet).
		WithExplanationf("The command exited with code 0, but its %s matched none of `expect.%s`: %s.", failed.stream, failed.stream, quoteAll(failed.sources)).
		WithContext("expect", string(failed.stream)).
		WithHint("Set `retry` to poll until the output matches; Atmos retries an expect mismatch only when retry is set").
		Err()
}

func (m *Matcher) firstFailure(stdout, stderr string) *rule {
	if m == nil {
		return nil
	}
	for i := range m.rules {
		r := &m.rules[i]
		text := stdout
		switch r.stream {
		case StreamStderr:
			text = stderr
		case StreamOutput:
			text = joinOutput(stdout, stderr)
		case StreamStdout:
		}
		if !matchesAny(r.patterns, text) {
			return r
		}
	}
	return nil
}

// joinOutput places stderr after stdout on its own line, so a pattern anchored with ^ or $ never
// spans the boundary between the two streams.
func joinOutput(stdout, stderr string) string {
	if stdout == "" || stderr == "" || strings.HasSuffix(stdout, "\n") {
		return stdout + stderr
	}
	return stdout + "\n" + stderr
}

func matchesAny(patterns []*regexp.Regexp, text string) bool {
	for _, re := range patterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = fmt.Sprintf("%q", value)
	}
	return strings.Join(quoted, ", ")
}
