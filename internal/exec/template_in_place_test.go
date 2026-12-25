package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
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
