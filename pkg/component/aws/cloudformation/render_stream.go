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
			// A template that already starts a YAML document supplies its own marker.
			if !allJSON && !startsYAMLDocument(body) {
				sb.WriteString(yamlDocumentSeparator)
			}
		}
		sb.WriteString(body)
	}
	return sb.String()
}

// startsYAMLDocument reports whether a template already begins a YAML document with an explicit
// marker. Blank lines, comment lines and `%` directive lines before the first content line are
// part of the document's preamble and are skipped.
func startsYAMLDocument(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(line, "%") {
			continue
		}
		return isDocumentMarkerLine(line)
	}
	return false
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
