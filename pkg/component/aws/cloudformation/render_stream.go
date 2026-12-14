package cloudformation

import (
	"encoding/json"
	"maps"
	"strings"
	"sync"

	"github.com/cloudposse/atmos/pkg/data"
)

// bulkRenderStreamKey is the private flag through which a bulk `render` run hands
// its stream state to every component node (the graph copies flags to each node).
// It is not a CLI flag.
const bulkRenderStreamKey = "bulk-render-stream"

// yamlDocumentSeparator starts a new document in a YAML stream.
const yamlDocumentSeparator = "---\n"

// renderStream keeps `render --all` (and --affected/--tags/--labels) output
// parseable. It collects the rendered templates and writes them together once the
// run ends, because the format of the combined output depends on every template:
// when all templates are JSON the result is a JSON value stream (newline framing)
// that `jq` reads; otherwise it is a YAML document stream, with `---` between
// templates (JSON is valid YAML).
type renderStream struct {
	mu     sync.Mutex
	bodies []string
}

// withBulkRenderStream installs a render stream in a copy of flags for a bulk
// `render` run. Any other operation gets flags unchanged.
func withBulkRenderStream(operation Operation, flags map[string]any) map[string]any {
	if operation != OperationRender {
		return flags
	}
	result := maps.Clone(flags)
	if result == nil {
		result = make(map[string]any)
	}
	result[bulkRenderStreamKey] = &renderStream{}
	return result
}

// writeRenderedTemplate writes one rendered template. A single-component render
// writes the template exactly as rendered; a bulk render collects it for flushRenderStream.
func writeRenderedTemplate(flags map[string]any, body string) error {
	stream, _ := flags[bulkRenderStreamKey].(*renderStream)
	if stream == nil {
		return data.Write(body)
	}
	stream.add(body)
	return nil
}

// flushRenderStream writes the templates collected by a bulk render, if any.
func flushRenderStream(flags map[string]any) error {
	stream, _ := flags[bulkRenderStreamKey].(*renderStream)
	if stream == nil {
		return nil
	}
	if out := stream.combined(); out != "" {
		return data.Write(out)
	}
	return nil
}

func (s *renderStream) add(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies = append(s.bodies, body)
}

// combined joins the collected templates into one parseable stream.
func (s *renderStream) combined() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	allJSON := true
	for _, body := range s.bodies {
		if !json.Valid([]byte(strings.TrimSpace(body))) {
			allJSON = false
			break
		}
	}

	var sb strings.Builder
	for i, body := range s.bodies {
		if i > 0 {
			if !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteString("\n")
			}
			sb.WriteString(documentBoundary(body, allJSON))
		}
		sb.WriteString(body)
	}
	return sb.String()
}

// yamlDocumentEnd terminates the previous document before a `%` directive, which only
// applies to the document that follows an explicit document end.
const yamlDocumentEnd = "...\n"

// documentBoundary returns what separates a template from the stream before it. A template that
// already starts a YAML document supplies its own marker; one whose preamble holds a directive
// needs the previous document ended first (YAML 1.2.2, section 9.1.1).
func documentBoundary(body string, allJSON bool) string {
	if allJSON {
		return ""
	}
	marked, directive := yamlPreamble(body)
	switch {
	case directive:
		return yamlDocumentEnd
	case marked:
		return ""
	}
	return yamlDocumentSeparator
}

// startsYAMLDocument reports whether a template already begins a YAML document with an explicit
// marker, after any preamble.
func startsYAMLDocument(body string) bool {
	marked, _ := yamlPreamble(body)
	return marked
}

// yamlLineBreaks normalizes CRLF and CR-only line breaks for detection; emitted bodies are untouched.
var yamlLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// yamlPreamble scans the lines before a template's first content line. Blank lines, comment lines
// and `%` directive lines are part of the preamble. It reports whether the first content line is a
// document marker and whether the preamble contains a directive.
func yamlPreamble(body string) (marked, directive bool) {
	for _, line := range strings.Split(yamlLineBreaks.Replace(body), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "%"):
			directive = true
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
		default:
			return isDocumentMarkerLine(line), directive
		}
	}
	return false, directive
}

// isDocumentMarkerLine reports whether line is a `---` marker, optionally followed by content
// after whitespace.
func isDocumentMarkerLine(line string) bool {
	if !strings.HasPrefix(line, "---") {
		return false
	}
	rest := line[len("---"):]
	return rest == "" || rest[0] == ' ' || rest[0] == '\t'
}
