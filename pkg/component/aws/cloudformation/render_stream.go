package cloudformation

import (
	"maps"
	"strings"

	"github.com/cloudposse/atmos/pkg/data"
)

// bulkRenderStreamKey is the private flag through which a bulk `render` run hands
// its stream state to every component node (the graph copies flags to each node).
// It is not a CLI flag.
const bulkRenderStreamKey = "bulk-render-stream"

// yamlDocumentSeparator starts a new document in a YAML stream.
const yamlDocumentSeparator = "---\n"

// renderStream keeps `render --all` (and --affected/--tags/--labels) output
// parseable: each template starts on its own line, and YAML documents are
// separated by `---`. Consecutive JSON templates are separated by a newline
// only, so an all-JSON run stays a JSON value stream that `jq` reads.
type renderStream struct {
	// written counts the templates already written.
	written int
	// previousJSON reports whether the last template written was JSON.
	previousJSON bool
	// endsWithNewline reports whether the last template ended with a newline.
	endsWithNewline bool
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
// writes the template exactly as rendered; a bulk render separates templates.
func writeRenderedTemplate(flags map[string]any, body string) error {
	stream, _ := flags[bulkRenderStreamKey].(*renderStream)
	if stream == nil {
		return data.Write(body)
	}
	return data.Write(stream.next(body))
}

// next returns body preceded by the separator it needs in the stream, and records it.
func (s *renderStream) next(body string) string {
	isJSON := isJSONTemplate(body)
	var prefix string
	if s.written > 0 {
		if !s.endsWithNewline {
			prefix = "\n"
		}
		// JSON is valid YAML, so a `---` keeps a mixed stream a valid YAML
		// stream. Only a run of JSON templates omits it.
		if !s.previousJSON || !isJSON {
			prefix += yamlDocumentSeparator
		}
	}
	s.written++
	s.previousJSON = isJSON
	s.endsWithNewline = strings.HasSuffix(body, "\n")
	return prefix + body
}

// isJSONTemplate reports whether a template body is written in JSON. CloudFormation
// JSON templates are objects, so the first non-space character is an opening brace.
func isJSONTemplate(body string) bool {
	return strings.HasPrefix(strings.TrimSpace(body), "{")
}
