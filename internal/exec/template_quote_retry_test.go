package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestProcessTmplWithDatasources_ApostropheInSingleQuotedScalar covers a template whose output
// contains a straight apostrophe. The section is serialized to YAML with the template in a
// single-quoted scalar, and the output used to end that scalar early.
func TestProcessTmplWithDatasources_ApostropheInSingleQuotedScalar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tmpl string
		want string
	}{
		{
			name: "apostrophe",
			tmpl: "msg: '{{ .text }}'\n",
			want: "it's fine",
		},
		{
			name: "apostrophe and colon",
			tmpl: "msg: '{{ toJson .obj }}'\n",
			want: `{"instruction":"Take the user's input text: improve it."}`,
		},
		{
			name: "text around the action",
			tmpl: "msg: '{{ .text }} and {{ .text }}'\n",
			want: "it's fine and it's fine",
		},
		{
			name: "no apostrophe is unchanged",
			tmpl: "msg: '{{ .plain }}'\n",
			want: "plain: value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &schema.AtmosConfiguration{}
			cfg.Templates.Settings.Enabled = true
			cfg.Templates.Settings.Sprig.Enabled = true
			cfg.Templates.Settings.Gomplate.Enabled = true

			data := map[string]any{
				"text":  "it's fine",
				"plain": "plain: value",
				"obj":   map[string]any{"instruction": "Take the user's input text: improve it."},
			}

			rendered, err := ProcessTmplWithDatasources(cfg, &schema.ConfigAndStacksInfo{}, schema.Settings{},
				"apostrophe", tt.tmpl, data, false)
			require.NoError(t, err)

			var out map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(rendered), &out))
			assert.Equal(t, tt.want, out["msg"])
		})
	}
}

func TestEscapeSingleQuotedTemplateOutput(t *testing.T) {
	t.Parallel()

	t.Run("leaves control flow and trim markers alone", func(t *testing.T) {
		t.Parallel()

		for _, text := range []string{
			"a: '{{ if .x }}y{{ end }}'\n",
			"a: '{{- .x }}'\n",
			"a: '{{ $v := .x }}{{ $v }}'\n",
			"a: plain {{ .x }}\n",
			"a: b\n",
		} {
			_, ok := escapeSingleQuotedTemplateOutput(text, "{{", "}}")
			assert.False(t, ok, text)
		}
	})

	t.Run("pipes an action containing a delimiter inside a string", func(t *testing.T) {
		t.Parallel()

		got, ok := escapeSingleQuotedTemplateOutput("a: '{{ printf \"}}%s\" .x }}'\n", "{{", "}}")
		require.True(t, ok)
		assert.Contains(t, got, `printf "}}%s" .x | `+quoteFuncName)
	})
}
