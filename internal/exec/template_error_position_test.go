package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestRemapReserializedTemplateError covers how a template error position in re-serialized text is mapped back to the
// source, and when it is removed instead.
func TestRemapReserializedTemplateError(t *testing.T) {
	const name = "catalog/app.yaml.tmpl"
	// Re-serialized text: keys sorted, comments dropped, quotes changed.
	rendered := "components:\n  vars:\n    a: x\nimport:\n  - path: mixins/{{ .stage | default \"p\" }}\n"

	tests := []struct {
		name     string
		source   string
		rendered string
		msg      string
		want     string
	}{
		{
			name:     "line and column map to the action in the source",
			source:   "import:\n  - path: 'mixins/{{ .stage | default \"p\" }}'\ncomponents:\n  vars:\n    a: x\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:5:21: executing "catalog/app.yaml.tmpl" at <.stage>: map has no entry for key "stage"`,
			// The action starts at offset 17 in the rendered line and at offset 18 in the source line.
			want: `template: catalog/app.yaml.tmpl:2:22: executing "catalog/app.yaml.tmpl" at <.stage>: map has no entry for key "stage"`,
		},
		{
			name:     "line without a column (parse error) maps when the line has one action",
			source:   "# header\nimport:\n  - path: 'mixins/{{ .stage | default \"p\" }}'\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:5: function "nope" not defined`,
			want:     `template: catalog/app.yaml.tmpl:3: function "nope" not defined`,
		},
		{
			name:     "action that appears twice in the source loses its position",
			source:   "# {{ .stage | default \"p\" }}\nimport:\n  - path: 'mixins/{{ .stage | default \"p\" }}'\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:5:21: executing "catalog/app.yaml.tmpl" at <.stage>: boom`,
			want:     `template: catalog/app.yaml.tmpl: executing "catalog/app.yaml.tmpl" at <.stage>: boom`,
		},
		{
			name:     "action not found in the source loses its position",
			source:   "import:\n  - path: mixins/{{.stage}}\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:5:21: executing "catalog/app.yaml.tmpl" at <.stage>: boom`,
			want:     `template: catalog/app.yaml.tmpl: executing "catalog/app.yaml.tmpl" at <.stage>: boom`,
		},
		{
			name:     "column outside any action loses its position",
			source:   "x\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:5:2: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "line without a column and two actions on it loses its position",
			source:   "a: '{{ .x }} {{ .y }}'\n",
			rendered: "a: '{{ .x }} {{ .y }}'\nb: c\n",
			msg:      `template: catalog/app.yaml.tmpl:1: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "line past the end of the rendered text loses its position",
			source:   "x\n",
			rendered: rendered,
			msg:      `template: catalog/app.yaml.tmpl:99:1: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "unterminated action loses its position",
			source:   "x\n",
			rendered: "a: {{ .x\n",
			msg:      `template: catalog/app.yaml.tmpl:1:4: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "YAML single-quote escaping in the re-serialized action still maps",
			source:   "a: \"{{ .x | default 'y' }}\"\n",
			rendered: "b: c\na: '{{ .x | default ''y'' }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:2:7: boom`,
			want:     `template: catalog/app.yaml.tmpl:1:7: boom`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := errors.New(tt.msg)
			got := remapReserializedTemplateError(original, name, tt.rendered, tt.source)
			require.Error(t, got)
			assert.Equal(t, tt.want, got.Error())
			assert.ErrorIs(t, got, original, "the original error stays reachable")
		})
	}
}

// TestRemapReserializedTemplateError_LeavesErrorUnchanged verifies the cases where nothing is rewritten: no error,
// text that was not re-serialized, and a message without a position for this template.
func TestRemapReserializedTemplateError_LeavesErrorUnchanged(t *testing.T) {
	assert.NoError(t, remapReserializedTemplateError(nil, "t", "a", "b"))

	err := errors.New(`template: t:9:3: boom`)
	assert.Same(t, err, remapReserializedTemplateError(err, "t", "same", "same"), "text that was not re-serialized keeps its position")

	other := errors.New(`template: other.tmpl:9:3: boom`)
	assert.Same(t, other, remapReserializedTemplateError(other, "t", "a", "b"), "a position for another template is left alone")

	for _, msg := range []string{`template: t:99999999999999999999:3: boom`, `template: t:9:99999999999999999999: boom`} {
		overflow := errors.New(msg)
		assert.Same(t, overflow, remapReserializedTemplateError(overflow, "t", "a", "b"), "an unparsable position is left alone")
	}
}

// TestRemapReserializedTemplateError_PreservesSentinel verifies that errors.Is still finds a sentinel wrapped by the
// template error after its message is rewritten.
func TestRemapReserializedTemplateError_PreservesSentinel(t *testing.T) {
	wrapped := errors.Join(errUtils.ErrInvalidStackManifest, errors.New(`template: t:2:3: boom`))
	got := remapReserializedTemplateError(wrapped, "t", "a\nb: {{ .x }}\n", "x")
	assert.ErrorIs(t, got, errUtils.ErrInvalidStackManifest)
	assert.NotContains(t, got.Error(), "t:2:3")
}
