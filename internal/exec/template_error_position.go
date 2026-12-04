package exec

import (
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// Submatch indices in the template position match: the line number and the optional column number.
const (
	positionLineStart = 2
	positionLineEnd   = 3
	positionColStart  = 4
	positionColEnd    = 5
)

// templatePositionError replaces the message of a template error whose position was rewritten, while keeping the
// original error reachable for errors.Is and errors.As.
type templatePositionError struct {
	msg string
	err error
}

func (e *templatePositionError) Error() string {
	defer perf.Track(nil, "exec.templatePositionError.Error")()

	return e.msg
}

func (e *templatePositionError) Unwrap() error {
	defer perf.Track(nil, "exec.templatePositionError.Unwrap")()

	return e.err
}

// templatePosition is a `NAME:LINE[:COL]:` location found in a text/template error message.
type templatePosition struct {
	// start and end delimit the `LINE[:COL]` part of the message.
	start, end int
	line       int
	// col is the 0-based byte offset within the line, or -1 when the message has no column (parse errors).
	col int
}

// remapReserializedTemplateError makes the position in a template error refer to the source file when the text that
// text/template parsed differs from the source. That happens for an import with a context, which is parsed as YAML and
// written back out before rendering (keys sorted, comments dropped), and when protection replaces auth, YAML literal
// or Starlark sections with placeholders. The failing template action is located in the parsed text and in the source:
// when both locations are unambiguous, the position is rewritten to the source position; otherwise the position is
// removed, because a wrong position sends the user to an unrelated line. When commentsDropped is set, the parsed text
// was re-serialized from the YAML data, so actions inside YAML comments of the source were never evaluated.
func remapReserializedTemplateError(err error, name, parsed, source string, commentsDropped bool) error {
	if err == nil || parsed == "" || parsed == source {
		return err
	}
	msg := err.Error()
	pos, ok := findTemplatePosition(msg, name)
	if !ok {
		return err
	}
	replacement := ""
	if line, col, found := sourcePosition(pos, parsed, source, commentsDropped, delimiters.Default()); found {
		replacement = formatTemplatePosition(line, col)
	}
	// Without a mapped position, `NAME:LINE:COL:` becomes `NAME:`.
	newMsg := msg[:pos.start] + replacement + msg[pos.end:]
	if replacement == "" {
		newMsg = msg[:pos.start-1] + msg[pos.end:]
	}
	return &templatePositionError{msg: newMsg, err: err}
}

// findTemplatePosition finds the first `template: NAME:LINE[:COL]:` location in msg.
func findTemplatePosition(msg, name string) (templatePosition, bool) {
	re := regexp.MustCompile(`template: ` + regexp.QuoteMeta(name) + `:(\d+)(?::(\d+))?:`)
	m := re.FindStringSubmatchIndex(msg)
	if m == nil {
		return templatePosition{}, false
	}
	line, err := strconv.Atoi(msg[m[positionLineStart]:m[positionLineEnd]])
	if err != nil {
		return templatePosition{}, false
	}
	pos := templatePosition{start: m[positionLineStart], end: m[positionLineEnd], line: line, col: -1}
	if m[positionColStart] >= 0 {
		col, err := strconv.Atoi(msg[m[positionColStart]:m[positionColEnd]])
		if err != nil {
			return templatePosition{}, false
		}
		pos.col, pos.end = col, m[positionColEnd]
	}
	return pos, true
}

// sourcePosition maps pos in parsed to a line and column in source by the text of the template action at pos. The
// column is -1 when pos has none, or when the action is spelled differently in the source.
func sourcePosition(pos templatePosition, parsed, source string, commentsDropped bool, delims delimiters.Delimiters) (int, int, bool) {
	lines := strings.Split(parsed, "\n")
	if pos.line < 1 || pos.line > len(lines) {
		return 0, 0, false
	}
	action, actionStart, ok := actionAt(lines[pos.line-1], pos.col, delims)
	// The action must occur once in the parsed text: a repeated action, such as one an import context injected,
	// cannot be told apart from the others.
	if !ok || strings.Count(parsed, action) != 1 {
		return 0, 0, false
	}
	match, ok := uniqueSourceMatch(source, action)
	if !ok {
		return 0, 0, false
	}
	// After re-serialization, an action that only appears in a YAML comment of the source was never evaluated, so the
	// failing action must be the source's only occurrence in a key or value.
	if commentsDropped && !singleYAMLScalarOccurrence(source, action) {
		return 0, 0, false
	}
	line := 1 + strings.Count(source[:match.index], "\n")
	// Collapsing doubled quotes shifts offsets inside the action, so only the line is reliable then.
	if pos.col < 0 || match.collapsed {
		return line, -1, true
	}
	lineStart := strings.LastIndex(source[:match.index], "\n") + 1
	// Keep the offset of the reported position within the action.
	return line, match.index - lineStart + pos.col - actionStart, true
}

// actionAt returns the template action on line that contains byte offset col, and the offset where it starts. With
// no column (col < 0), the line must hold exactly one action.
func actionAt(line string, col int, delims delimiters.Delimiters) (string, int, bool) {
	type span struct{ start, end int }
	var actions []span
	for offset := 0; offset < len(line); {
		start := strings.Index(line[offset:], delims.Left)
		if start < 0 {
			break
		}
		start += offset
		end := strings.Index(line[start+len(delims.Left):], delims.Right)
		if end < 0 {
			break
		}
		end += start + len(delims.Left) + len(delims.Right)
		actions = append(actions, span{start, end})
		offset = end
	}
	if col < 0 {
		if len(actions) != 1 {
			return "", 0, false
		}
		return line[actions[0].start:actions[0].end], actions[0].start, true
	}
	for _, a := range actions {
		if col >= a.start && col < a.end {
			return line[a.start:a.end], a.start, true
		}
	}
	return "", 0, false
}

// sourceMatch is the location of a template action in the source.
type sourceMatch struct {
	index int
	// collapsed reports that the source spells the action with YAML's doubled single quotes collapsed.
	collapsed bool
}

// uniqueSourceMatch returns the only location of action in source. A YAML single-quoted scalar writes a single quote as
// two, so the re-serialized action is also searched with doubled quotes collapsed; occurrences of both spellings count,
// and more than one location in total is ambiguous.
func uniqueSourceMatch(source, action string) (sourceMatch, bool) {
	var matches []sourceMatch
	for _, idx := range allIndexes(source, action) {
		matches = append(matches, sourceMatch{index: idx})
	}
	if collapsed := strings.ReplaceAll(action, "''", "'"); collapsed != action {
		for _, idx := range allIndexes(source, collapsed) {
			matches = append(matches, sourceMatch{index: idx, collapsed: true})
		}
	}
	if len(matches) != 1 {
		return sourceMatch{}, false
	}
	return matches[0], true
}

// allIndexes returns the start of every non-overlapping occurrence of substr in s.
func allIndexes(s, substr string) []int {
	var result []int
	for offset := 0; ; {
		idx := strings.Index(s[offset:], substr)
		if idx < 0 {
			return result
		}
		result = append(result, offset+idx)
		offset += idx + len(substr)
	}
}

// singleYAMLScalarOccurrence reports whether action occurs exactly once across the keys and values of the YAML
// document in source, in either spelling, ignoring comments. A source that does not parse as YAML is not considered.
func singleYAMLScalarOccurrence(source, action string) bool {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(source), &root); err != nil {
		return false
	}
	spellings := []string{action}
	if collapsed := strings.ReplaceAll(action, "''", "'"); collapsed != action {
		spellings = append(spellings, collapsed)
	}
	return countInScalars(&root, spellings) == 1
}

// countInScalars counts the occurrences of the given spellings in the scalar keys and values under node.
func countInScalars(node *yaml.Node, spellings []string) int {
	count := 0
	if node.Kind == yaml.ScalarNode {
		for _, s := range spellings {
			count += strings.Count(node.Value, s)
		}
	}
	for _, child := range node.Content {
		count += countInScalars(child, spellings)
	}
	return count
}

// formatTemplatePosition formats a LINE[:COL] location the way text/template does.
func formatTemplatePosition(line, col int) string {
	if col < 0 {
		return strconv.Itoa(line)
	}
	return strconv.Itoa(line) + ":" + strconv.Itoa(col)
}
