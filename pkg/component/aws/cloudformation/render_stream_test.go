package cloudformation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A bulk render separates templates so the combined output stays parseable.
func TestRenderStream_SeparatesTemplates(t *testing.T) {
	const yamlA = "Resources:\n  A:\n    Type: AWS::SNS::Topic\n"
	const yamlNoNewline = "Resources: {}"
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags := withBulkRenderStream(OperationRender, map[string]any{})
			out := captureStdout(t, func() {
				for _, body := range tt.bodies {
					require.NoError(t, writeRenderedTemplate(flags, body))
				}
			})
			assert.Equal(t, tt.want, out)
		})
	}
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
