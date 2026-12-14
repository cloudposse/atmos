package cloudformation

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// A bulk render combines templates into one parseable stream.
func TestRenderStream_SeparatesTemplates(t *testing.T) {
	const yamlA = "Resources:\n  A:\n    Type: AWS::SNS::Topic\n"
	const yamlNoNewline = "Resources: {}"
	const yamlMarked = "---\nResources:\n  M: {}\n"
	const yamlFlow = "{Resources: {Topic: {Type: \"AWS::SNS::Topic\"}}}\n"
	const jsonA = "{\"Resources\": {}}\n"
	const jsonNoNewline = "{\"Resources\": {\"B\": {}}}"

	tests := []struct {
		name   string
		bodies []string
		want   string
	}{
		{name: "single template is unchanged", bodies: []string{yamlA}, want: yamlA},
		{name: "yaml documents get a separator", bodies: []string{yamlA, yamlA}, want: yamlA + "---\n" + yamlA},
		{name: "missing trailing newline is added", bodies: []string{yamlNoNewline, yamlA}, want: yamlNoNewline + "\n---\n" + yamlA},
		{name: "json templates form a value stream", bodies: []string{jsonA, jsonNoNewline, jsonA}, want: jsonA + jsonNoNewline + "\n" + jsonA},
		{name: "mixed stream stays valid yaml", bodies: []string{jsonA, yamlA, jsonA}, want: jsonA + "---\n" + yamlA + "---\n" + jsonA},
		{name: "json then json then yaml separates every document", bodies: []string{jsonA, jsonA, yamlA}, want: jsonA + "---\n" + jsonA + "---\n" + yamlA},
		{name: "existing document marker is not doubled", bodies: []string{yamlA, yamlMarked}, want: yamlA + yamlMarked},
		{name: "flow style yaml is not treated as json", bodies: []string{yamlFlow, yamlFlow}, want: yamlFlow + "---\n" + yamlFlow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := withBulkRenderStream(OperationRender, map[string]any{})
			out := captureStdout(t, func() {
				for _, body := range tt.bodies {
					require.NoError(t, writeRenderedTemplate(flags, body))
				}
				require.NoError(t, flushRenderStream(flags))
			})
			assert.Equal(t, tt.want, out)
		})
	}
}

// Flushing without a stream or without templates writes nothing.
func TestFlushRenderStream_Empty(t *testing.T) {
	out := captureStdout(t, func() {
		require.NoError(t, flushRenderStream(nil))
		require.NoError(t, flushRenderStream(withBulkRenderStream(OperationRender, nil)))
	})
	assert.Empty(t, out)
}

// A single-component render writes the template exactly as rendered.
func TestWriteRenderedTemplate_SingleComponentUnchanged(t *testing.T) {
	out := captureStdout(t, func() {
		require.NoError(t, writeRenderedTemplate(map[string]any{}, "Resources: {}"))
		require.NoError(t, writeRenderedTemplate(nil, "Resources: {}"))
	})
	assert.Equal(t, "Resources: {}Resources: {}", out)
}

// Only render installs a stream, and never in the caller's map.
func TestWithBulkRenderStream(t *testing.T) {
	original := map[string]any{"foo": "bar"}
	assert.Equal(t, original, withBulkRenderStream(OperationApply, original))

	result := withBulkRenderStream(OperationRender, original)
	assert.NotContains(t, original, bulkRenderStreamKey)
	assert.Equal(t, "bar", result["foo"])
	assert.IsType(t, &renderStream{}, result[bulkRenderStreamKey])

	fromNil := withBulkRenderStream(OperationRender, nil)
	assert.IsType(t, &renderStream{}, fromNil[bulkRenderStreamKey])
}

// A template that carries a document marker after its preamble is not given a second one.
func TestStartsYAMLDocument(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "marker first", body: "---\nA: 1\n", want: true},
		{name: "marker with trailing content", body: "--- !tag\nA: 1\n", want: true},
		{name: "marker alone", body: "---", want: true},
		{name: "leading blank lines", body: "\n\n---\nA: 1\n", want: true},
		{name: "leading comment", body: "# generated\n---\nA: 1\n", want: true},
		{name: "indented comment and blank line", body: "  # note\n\n---\nA: 1\n", want: true},
		{name: "directive then marker", body: "%YAML 1.2\n---\nA: 1\n", want: true},
		{name: "comment, directive and CRLF", body: "# c\r\n%TAG ! tag:example.com,2000:\r\n---\r\nA: 1\r\n", want: true},
		{name: "no marker", body: "A: 1\n", want: false},
		{name: "comment then content", body: "# c\nA: 1\n---\nB: 2\n", want: false},
		{name: "marker-like key", body: "---a: 1\n", want: false},
		{name: "indented marker is content", body: "  ---\nA: 1\n", want: false},
		{name: "CR-only line breaks", body: "---\rA: 1\r", want: true},
		{name: "CR-only preamble", body: "# c\r%YAML 1.2\r---\rA: 1\r", want: true},
		{name: "CR-only without marker", body: "# c\rA: 1\r", want: false},
		{name: "empty", body: "", want: false},
		{name: "only comments", body: "# c\n# d\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, startsYAMLDocument(tt.body))
		})
	}
}

// The preamble is preserved and a separator is added only for unmarked templates.
func TestRenderStream_MarkerAfterPreamble(t *testing.T) {
	const plain = "Resources: {}\n"
	const preambled = "# generated\n%YAML 1.1\n---\nResources:\n  B: {}\n"
	const markedComment = "# generated\n---\nResources:\n  C: {}\n"
	const commented = "# only a comment\nResources: {}\n"

	tests := []struct {
		name   string
		bodies []string
		want   string
		docs   int
	}{
		{name: "directive preamble ends the previous document first", bodies: []string{plain, preambled}, want: plain + "...\n" + preambled, docs: 2},
		{name: "comment preamble before a marker is not doubled", bodies: []string{plain, markedComment}, want: plain + markedComment, docs: 2},
		{name: "comment-only preamble still gets a separator", bodies: []string{plain, commented}, want: plain + "---\n" + commented, docs: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := withBulkRenderStream(OperationRender, map[string]any{})
			out := captureStdout(t, func() {
				for _, body := range tt.bodies {
					require.NoError(t, writeRenderedTemplate(flags, body))
				}
				require.NoError(t, flushRenderStream(flags))
			})
			assert.Equal(t, tt.want, out)

			// The combined stream decodes into exactly the expected documents.
			dec := yaml.NewDecoder(strings.NewReader(out))
			count := 0
			for {
				var doc map[string]any
				err := dec.Decode(&doc)
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err)
				count++
			}
			assert.Equal(t, tt.docs, count)
		})
	}
}
