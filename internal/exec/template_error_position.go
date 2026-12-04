package exec

import (
	"regexp"
	"strconv"
	"strings"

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

// remapReserializedTemplateError makes the position in a template error refer to the source file when the template
// was rendered from re-serialized text instead of the source. An import with a context is parsed as YAML and written
// back out before rendering, which sorts keys and drops comments, so a line and column reported by text/template point
// at that re-serialized text. The failing template action is located in the re-serialized text and searched for in
// the source: when it appears there exactly once, the position is rewritten to the source position; otherwise the
// position is removed, because a wrong position sends the user to an unrelated line.
func remapReserializedTemplateError(err error, name, rendered, source string) error {
	if err == nil || rendered == source {
		return err
	}
	msg := err.Error()
	pos, ok := findTemplatePosition(msg, name)
	if !ok {
		return err
	}
	replacement := ""
	if line, col, found := sourcePosition(pos, rendered, source, delimiters.Default()); found {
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

// sourcePosition maps pos in rendered to a line and column in source by the text of the template action at pos. The
// column is -1 when pos has none.
func sourcePosition(pos templatePosition, rendered, source string, delims delimiters.Delimiters) (int, int, bool) {
	lines := strings.Split(rendered, "\n")
	if pos.line < 1 || pos.line > len(lines) {
		return 0, 0, false
	}
	action, actionStart, ok := actionAt(lines[pos.line-1], pos.col, delims)
	if !ok {
		return 0, 0, false
	}
	idx, ok := uniqueIndex(source, action)
	if !ok {
		return 0, 0, false
	}
	line := 1 + strings.Count(source[:idx], "\n")
	if pos.col < 0 {
		return line, -1, true
	}
	lineStart := strings.LastIndex(source[:idx], "\n") + 1
	// Keep the offset of the reported position within the action.
	return line, idx - lineStart + pos.col - actionStart, true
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

// uniqueIndex returns the index of the only occurrence of action in source. A YAML single-quoted scalar writes a
// single quote as two, so a re-serialized action is also tried with doubled quotes collapsed.
func uniqueIndex(source, action string) (int, bool) {
	for _, candidate := range []string{action, strings.ReplaceAll(action, "''", "'")} {
		if strings.Count(source, candidate) == 1 {
			return strings.Index(source, candidate), true
		}
	}
	return 0, false
}

// formatTemplatePosition formats a LINE[:COL] location the way text/template does.
func formatTemplatePosition(line, col int) string {
	if col < 0 {
		return strconv.Itoa(line)
	}
	return strconv.Itoa(line) + ":" + strconv.Itoa(col)
}
