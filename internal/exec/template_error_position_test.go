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
		// keepComments models protected text that was not re-serialized, so source comments were rendered.
		keepComments bool
		// input overrides the renderer input when protection changed it into a different parsed text.
		input string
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
			name:     "YAML single-quote escaping maps the line only, since the offset inside the action changes",
			source:   "a: \"{{ .x | default 'y' }}\"\n",
			rendered: "b: c\na: '{{ .x | default ''y'' }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:2:7: boom`,
			want:     `template: catalog/app.yaml.tmpl:1: boom`,
		},
		{
			// The folded scalar is re-serialized single-quoted, which doubles the apostrophe.
			name:     "folded scalar with an apostrophe maps the line only",
			source:   "a: >-\n  {{ printf \"it's %s\" .missing }}\n",
			rendered: "a: '{{ printf \"it''s %s\" .missing }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:1:23: executing "catalog/app.yaml.tmpl" at <.missing>: boom`,
			want:     `template: catalog/app.yaml.tmpl:2: executing "catalog/app.yaml.tmpl" at <.missing>: boom`,
		},
		{
			// The failing action from `a` matches the raw text of `b`; both spellings count, so this is ambiguous.
			name:     "the two spellings at different source locations lose the position",
			source:   "a: >-\n  {{ printf \"it's %s\" .missing }}\nb: >-\n  {{ printf \"it''s %s\" .missing }}\n",
			rendered: "a: '{{ printf \"it''s %s\" .missing }}'\nb: '{{ printf \"it''''s %s\" .missing }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:1:23: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			// The import context supplies the failing action, and the only source occurrence is a dropped comment
			// that was never evaluated.
			name:     "action injected by the context does not map to a dropped comment",
			source:   "# {{ .missing }}\nvalue: '{{ .payload }}'\n",
			rendered: "value: '{{ .missing }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:1:11: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "action repeated in the parsed text loses its position",
			source:   "a: '{{ .x }}'\nb: '{{ .p }}'\n",
			rendered: "a: '{{ .x }}'\nb: '{{ .x }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:2:7: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			name:     "source that is not valid YAML loses the position after re-serialization",
			source:   "a: [{{ .x }}\n",
			rendered: "z: 1\na: '{{ .x }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:2:7: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
		{
			// Protection changes the parsed text without re-serialization. Comments are then rendered, so an action
			// in a comment is a real occurrence, and the column follows the parsed text.
			name:         "protected text without re-serialization maps to an action in a comment",
			source:       "a: !literal some-long-value\n# {{ .missing }}\n",
			rendered:     "a: __P0__\n#   {{ .missing }}\n",
			msg:          `template: catalog/app.yaml.tmpl:2:8: boom`,
			want:         `template: catalog/app.yaml.tmpl:2:6: boom`,
			keepComments: true,
		},
		{
			// The context injects the failing action through `{{ .payload }}`. Its only source occurrence is in auth
			// identity env, which protection replaced before rendering, so it was never evaluated.
			name:     "action in a protected source span is not attributed",
			source:   "auth:\n  identities:\n    svc:\n      spec:\n        env:\n          TOKEN: '{{ .missing }}'\nvalue: '{{ .payload }}'\n",
			input:    "auth:\n    identities:\n        svc:\n            spec:\n                env:\n                    TOKEN: '{{ .missing }}'\nvalue: '{{ .missing }}'\n",
			rendered: "auth:\n    identities:\n        svc:\n            spec:\n                env:\n                    TOKEN: __P0__\nvalue: '{{ .missing }}'\n",
			msg:      `template: catalog/app.yaml.tmpl:7:11: boom`,
			want:     `template: catalog/app.yaml.tmpl: boom`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := errors.New(tt.msg)
			// By default the parsed text is the re-serialized input, without protection.
			input := tt.input
			if input == "" {
				input = tt.rendered
				if tt.keepComments {
					input = tt.source
				}
			}
			got := remapReserializedTemplateError(original, name, templateTexts{source: tt.source, input: input, parsed: tt.rendered})
			require.Error(t, got)
			assert.Equal(t, tt.want, got.Error())
			assert.ErrorIs(t, got, original, "the original error stays reachable")
		})
	}
}

// TestRemapReserializedTemplateError_LeavesErrorUnchanged verifies the cases where nothing is rewritten: no error,
// text that was not re-serialized, and a message without a position for this template.
func TestRemapReserializedTemplateError_LeavesErrorUnchanged(t *testing.T) {
	assert.NoError(t, remapReserializedTemplateError(nil, "t", templateTexts{source: "b", input: "a", parsed: "a"}))

	err := errors.New(`template: t:9:3: boom`)
	assert.Same(t, err, remapReserializedTemplateError(err, "t", templateTexts{source: "same", input: "same", parsed: "same"}), "text that was not re-serialized keeps its position")
	assert.Same(t, err, remapReserializedTemplateError(err, "t", templateTexts{source: "source", input: "other"}), "no parsed text (protection failed) keeps the error")

	other := errors.New(`template: other.tmpl:9:3: boom`)
	assert.Same(t, other, remapReserializedTemplateError(other, "t", templateTexts{source: "b", input: "a", parsed: "a"}), "a position for another template is left alone")

	for _, msg := range []string{`template: t:99999999999999999999:3: boom`, `template: t:9:99999999999999999999: boom`} {
		overflow := errors.New(msg)
		assert.Same(t, overflow, remapReserializedTemplateError(overflow, "t", templateTexts{source: "b", input: "a", parsed: "a"}), "an unparsable position is left alone")
	}
}

// TestRemapReserializedTemplateError_PreservesSentinel verifies that errors.Is still finds a sentinel wrapped by the
// template error after its message is rewritten.
func TestRemapReserializedTemplateError_PreservesSentinel(t *testing.T) {
	wrapped := errors.Join(errUtils.ErrInvalidStackManifest, errors.New(`template: t:2:3: boom`))
	got := remapReserializedTemplateError(wrapped, "t", templateTexts{source: "x", input: "a\nb: {{ .x }}\n", parsed: "a\nb: {{ .x }}\n"})
	assert.ErrorIs(t, got, errUtils.ErrInvalidStackManifest)
	assert.NotContains(t, got.Error(), "t:2:3")
}
