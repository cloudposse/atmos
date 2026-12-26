package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// componentVars returns the vars of components.terraform.app.
func componentVars(t *testing.T, res *schema.StackManifestProcessingResult) map[string]any {
	t.Helper()
	value := any(res.DeepMergedConfig)
	for _, key := range []string{"components", "terraform", "app", "vars"} {
		section, ok := value.(map[string]any)
		require.True(t, ok, key)
		value = section[key]
	}
	vars, ok := value.(map[string]any)
	require.True(t, ok)
	return vars
}

// TestImportContextValueOutputIsQuoted verifies that the output of a context value the manifest pass
// runs stays one string, both in a section and in the rest of the manifest.
func TestImportContextValueOutputIsQuoted(t *testing.T) {
	t.Setenv("ATMOS_TEST_QUOTED_OUTPUT", "it's")
	template := `locals:
  s: "it's"
vars:
  label: '{{ .payload }}'
components:
  terraform:
    app:
      vars:
        label: '{{ .payload }}'
        again: '{{ .payload }}'
`
	for name, tc := range map[string]struct {
		context  string
		expected any
	}{
		"apostrophe":   {"      prefix: \"it's\"\n      payload: '{{ .prefix }}-x'\n", "it's-x"},
		"literal text": {"      prefix: \"it's\"\n      payload: \"it's {{ .prefix | printf \\\"%s\\\" }}\"\n", "it's it's"},
		"line break":   {"      prefix: \"a\\n\\n b: c\\n\"\n      payload: '{{ .prefix }}-x'\n", "a\n\n b: c\n-x"},
		"control":      {"      prefix: \"\\x7f\\\\\"\n      payload: '{{ .prefix }}'\n", "\x7f\\"},
		"template":     {"      a: \"{{ .vars.domain }} it's\"\n      payload: '{{ .a }}-x'\n", "{{ .vars.domain }} it's-x"},
		"json":         {"      prefix: \"it's\"\n      payload: '{{ .prefix | toJson }}'\n", `"it's"`},
		"local":        {"      payload: '{{ .locals.s }}'\n", "it's"},
		"empty":        {"      prefix: \"\"\n      payload: '{{ .prefix }}'\n", ""},
		"number":       {"      prefix: 5\n      payload: '{{ .prefix }}'\n", "5"},
		"map":          {"      prefix: \"it's\"\n      payload:\n        k: ['{{ .prefix }}']\n", map[string]any{"k": []any{"it's"}}},
		"datasource": {
			"      payload: '{{ defineDatasource \"cfg\" \"env:///ATMOS_TEST_QUOTED_OUTPUT\" }}{{ include \"cfg\" }}'\n",
			"it's",
		},
	} {
		t.Run(name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{}
			atmosConfig.Templates.Settings.Enabled = true
			atmosConfig.Templates.Settings.Sprig.Enabled = true
			atmosConfig.Templates.Settings.Gomplate.Enabled = true
			res := loadImportedStack(t, atmosConfig, tc.context, template)
			assert.Equal(t, tc.expected, stackVars(t, res)["label"])
			assert.Equal(t, tc.expected, componentVars(t, res)["label"])
			assert.Equal(t, tc.expected, componentVars(t, res)["again"])
		})
	}
}

// TestDeferredManifestKeepsInPlaceTemplates verifies that a manifest whose rendering is put off until the
// component context exists gets its templates back instead of their placeholders.
func TestDeferredManifestKeepsInPlaceTemplates(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dev.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`locals:
  l: local
settings:
  s: '{{ "{{" }} .vars.q }} it''s'
vars:
  q: blue
components:
  terraform:
    app:
      vars:
        label: '{{ .settings.s }}'
        name: '{{ .atmos_component }}'
`), 0o600))
	res, err := ProcessYAMLConfigFile(
		&schema.AtmosConfiguration{}, dir, file, map[string]map[string]any{}, nil,
		false, false, false, false, nil, nil, nil, nil, "",
	)
	require.NoError(t, err)
	assert.Equal(t, "{{ .vars.q }} it's", componentVars(t, res)["label"])
	assert.Equal(t, "{{ .atmos_component }}", componentVars(t, res)["name"])
}

// TestImportContextFunctionKeepsPolicyOrigin verifies that a policy rule on source_file still applies to a
// YAML function whose argument is a template. The manifest attributes the function to the file that places
// it, and a section value keeps the file that wrote it, as for a function without templates.
func TestImportContextFunctionKeepsPolicyOrigin(t *testing.T) {
	t.Setenv("ATMOS_TEST_ORIGIN_DEV", "dev")
	const (
		manifest = "vars:\n  label: '{{ .payload }}'\n"
		section  = "locals:\n  l: x\nsettings:\n  s: '{{ .payload }}'\nvars:\n  label: '{{ .settings.s }}'\n"
		embedded = "locals:\n  l: x\nsettings:\n  s: '{{ .payload }}'\nvars:\n  label: 'x-{{ .settings.s }}'\n"
	)
	for name, tc := range map[string]struct {
		context, template, function, file string
		expected                          any
	}{
		"fixed":             {"      payload: !exec 'echo dev'\n", manifest, "exec", "tmpl.yaml.tmpl", "dev"},
		"exec":              {"      p: it's\n      payload: !exec 'echo \"{{ .p }}\"'\n", manifest, "exec", "tmpl.yaml.tmpl", "it's"},
		"env":               {"      p: DEV\n      payload: !env 'ATMOS_TEST_ORIGIN_{{ .p }}'\n", manifest, "env", "tmpl.yaml.tmpl", "dev"},
		"template":          {"      p: dev\n      payload: !template '{{ .p }}'\n", manifest, "template", "tmpl.yaml.tmpl", "dev"},
		"list":              {"      p: dev\n      payload: [!exec 'echo {{ .p }}']\n", manifest, "exec", "tmpl.yaml.tmpl", []any{"dev"}},
		"reference":         {"      other: !exec 'echo dev'\n      payload: '{{ .other }}'\n", manifest, "exec", "dev.yaml", "dev"},
		"section fixed":     {"      payload: !exec 'echo dev'\n", section, "exec", "dev.yaml", "dev"},
		"section":           {"      p: dev\n      payload: !exec 'echo {{ .p }}'\n", section, "exec", "dev.yaml", "dev"},
		"section index":     {"      p: {a: dev}\n      payload: !exec 'echo {{ index .p \"a\" }}'\n", section, "exec", "dev.yaml", "dev"},
		"section in a text": {"      p: dev\n      payload: !exec 'echo {{ .p }}'\n", embedded, "exec", "dev.yaml", "x-dev"},
	} {
		t.Run(name, func(t *testing.T) {
			load := func(file string) (map[string]any, error) {
				guard.ResetOrigins()
				templatePolicy(t, "function", "input.engine == 'yaml' && input.name == '"+tc.function+"' && input.source_file.endsWith('"+file+"')", nil)
				atmosConfig := &schema.AtmosConfiguration{}
				atmosConfig.Templates.Settings.Enabled = true
				res := loadImportedStack(t, atmosConfig, tc.context, tc.template)
				return ProcessCustomYamlTags(atmosConfig, stackVars(t, res), "", nil, nil)
			}
			_, err := load(tc.file)
			require.ErrorContains(t, err, "policy denied execution")
			vars, err := load("other.yaml")
			require.NoError(t, err)
			assert.Equal(t, tc.expected, vars["label"])
		})
	}
}

// TestInPlaceSequenceFunctionKeepsItsTag verifies that a function with a list argument is written back as a
// tagged list, with every item quoted.
func TestInPlaceSequenceFunctionKeepsItsTag(t *testing.T) {
	templates := &inPlaceTemplates{}
	value := templates.addSource(yamlsource.Source{Tag: "!ci.labels", Argument: `["{{ .p }}", "it's {{ .p }}"]`, Sequence: true})
	text, err := u.ConvertToYAML(map[string]any{"label": value})
	require.NoError(t, err)
	inserted := templates.insert(text)
	assert.Contains(t, inserted, "it's {{ .p }}")
	quoted, err := templates.quoteOutput(strings.ReplaceAll(inserted, "{{ .p }}", `a"b`))
	require.NoError(t, err)

	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(quoted), &document))
	label := document.Content[0].Content[1]
	assert.Equal(t, "!ci.labels", label.Tag)
	var items []string
	for _, item := range label.Content {
		items = append(items, item.Value)
	}
	assert.Equal(t, []string{`a"b`, `it's a"b`}, items)
}
