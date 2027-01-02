package exec

import (
	"bytes"
	"os"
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

func quoteRetryConfig() *schema.AtmosConfiguration {
	cfg := &schema.AtmosConfiguration{}
	cfg.Templates.Settings.Enabled = true
	cfg.Templates.Settings.Sprig.Enabled = true
	cfg.Templates.Settings.Gomplate.Enabled = true
	return cfg
}

// A retry for one broken scalar must not change another scalar that rendered correctly.
func TestProcessTmplWithDatasources_QuoteRetryKeepsWorkingScalars(t *testing.T) {
	t.Parallel()

	tmpl := "a: '{{ \"it''s\" }}'\nb: '{{ .y }}'\n"
	data := map[string]any{"y": "it's"}

	rendered, err := ProcessTmplWithDatasources(quoteRetryConfig(), &schema.ConfigAndStacksInfo{}, schema.Settings{},
		"keep", tmpl, data, false)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(rendered), &out))
	assert.Equal(t, "it's", out["a"])
	assert.Equal(t, "it's", out["b"])
}

// The retry renders the whole template again, so it must not repeat a file write, however the
// template reaches the file namespace.
func TestProcessTmplWithDatasources_QuoteRetryDoesNotRepeatSideEffects(t *testing.T) {
	tests := []struct {
		name   string
		update string
	}{
		{
			name:   "direct call",
			update: `{{ file.Write "counter.txt" (printf "%sx" (file.Read "counter.txt")) }}`,
		},
		{
			name:   "namespace in a variable",
			update: `{{ $f := file }}{{ $f.Write "counter.txt" (printf "%sx" ($f.Read "counter.txt")) }}`,
		},
		{
			name:   "parenthesized receiver",
			update: `{{ (file).Write "counter.txt" (printf "%sx" ((file).Read "counter.txt")) }}`,
		},
		{
			name:   "inline template",
			update: `{{ tpl "{{ file.Write \"counter.txt\" (printf \"%sx\" (file.Read \"counter.txt\")) }}" . }}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// file.Write only accepts paths inside the working directory.
			t.Chdir(t.TempDir())
			require.NoError(t, os.WriteFile("counter.txt", nil, 0o600))

			var doc bytes.Buffer
			require.NoError(t, yaml.NewEncoder(&doc).Encode(map[string]string{"update": tt.update, "msg": "{{ .text }}"}))

			_, err := ProcessTmplWithDatasources(quoteRetryConfig(), &schema.ConfigAndStacksInfo{}, schema.Settings{},
				"side-effects", doc.String(), map[string]any{"text": "it's fine"}, false)
			require.Error(t, err, "the unrepaired document is invalid YAML")

			content, err := os.ReadFile("counter.txt")
			require.NoError(t, err)
			assert.Equal(t, "x", string(content), "file.Write must run once")
		})
	}
}

// The retry keeps every file namespace method except Write usable.
func TestProcessTmplWithDatasources_QuoteRetryReadsFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("name.txt", []byte("it's"), 0o600))

	tmpl := "a: '{{ file.Read \"name.txt\" }}'\nb: '{{ file.Exists \"name.txt\" }}'\nc: '{{ (file.Stat \"name.txt\").Size }}'\n"
	rendered, err := ProcessTmplWithDatasources(quoteRetryConfig(), &schema.ConfigAndStacksInfo{}, schema.Settings{},
		"reads", tmpl, nil, false)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(rendered), &out))
	assert.Equal(t, map[string]any{"a": "it's", "b": "true", "c": "4"}, out)
}
