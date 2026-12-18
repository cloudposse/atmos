package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// validateStacksProject builds an isolated project with the given atmos.yaml extra
// configuration and stack manifest, and runs ValidateStacks against it.
func validateStacksProject(t *testing.T, extraAtmosYAML, manifest string) error {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks", "deploy"), 0o755))
	atmosYAML := "base_path: \".\"\n" +
		"stacks:\n  base_path: \"stacks\"\n  included_paths: [\"deploy/**/*\"]\n  name_template: \"{{ .vars.stage }}\"\n" +
		"logs:\n  level: \"Warning\"\n" + extraAtmosYAML
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "deploy", "dev.yaml"), []byte(manifest), 0o644))

	t.Chdir(dir)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return ValidateStacks(&atmosConfig)
}

func TestValidateStacks_DependencyEntries(t *testing.T) {
	const header = "vars:\n  stage: dev\ncomponents:\n  terraform:\n    vpc:\n      vars:\n        name: vpc\n    app:\n      vars:\n        name: app\n"

	t.Run("name and component naming different components is rejected", func(t *testing.T) {
		manifest := header + "      dependencies:\n        components:\n          - name: vpc\n            component: network\n"
		err := validateStacksProject(t, "", manifest)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "component 'app' (terraform)")
		assert.Contains(t, err.Error(), "both 'name' and 'component' set with different values")
	})

	t.Run("matching name and component pass", func(t *testing.T) {
		manifest := header + "      dependencies:\n        components:\n          - name: vpc\n            component: vpc\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})

	t.Run("name only passes", func(t *testing.T) {
		manifest := header + "      dependencies:\n        components:\n          - name: vpc\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})

	t.Run("templated name with a component is deferred", func(t *testing.T) {
		manifest := header + "      dependencies:\n        components:\n          - name: '{{ .vars.name }}'\n            component: vpc\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})

	t.Run("literal name with a templated component is deferred", func(t *testing.T) {
		manifest := "vars:\n  stage: dev\ncomponents:\n  terraform:\n    vpc:\n      vars:\n        name: vpc\n    app:\n      vars:\n        target: vpc\n" +
			"      dependencies:\n        components:\n          - name: vpc\n            component: '{{ .vars.target }}'\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})

	t.Run("literal name with a YAML function component is deferred", func(t *testing.T) {
		t.Setenv("DEP_TARGET", "vpc")
		manifest := header + "      dependencies:\n        components:\n          - name: vpc\n            component: !env DEP_TARGET\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})

	t.Run("literal name differing from a literal component is still rejected", func(t *testing.T) {
		manifest := header + "      dependencies:\n        components:\n          - name: other\n            component: vpc\n"
		require.Error(t, validateStacksProject(t, "", manifest))
	})

	t.Run("abstract components are not checked", func(t *testing.T) {
		manifest := "vars:\n  stage: dev\ncomponents:\n  terraform:\n    base:\n      metadata:\n        type: abstract\n" +
			"      dependencies:\n        components:\n          - name: vpc\n            component: network\n"
		require.NoError(t, validateStacksProject(t, "", manifest))
	})
}

func TestValidateStacks_StoreReferences(t *testing.T) {
	const stores = "stores:\n  prod/ssm:\n    type: aws-ssm-parameter-store\n    options:\n      region: us-east-1\n"
	manifest := func(value string) string {
		return "vars:\n  stage: dev\ncomponents:\n  terraform:\n    app:\n      vars:\n        value: " + value + "\n"
	}

	t.Run("store function naming an undefined store is rejected", func(t *testing.T) {
		err := validateStacksProject(t, stores, manifest("!store missing/ssm dev vpc vpc_id"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uses '!store' with the store 'missing/ssm'")
	})

	t.Run("store.get naming an undefined store is rejected", func(t *testing.T) {
		err := validateStacksProject(t, stores, manifest("!store.get missing/ssm /path/to/key"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uses '!store.get' with the store 'missing/ssm'")
	})

	t.Run("undefined store is rejected even with a default value", func(t *testing.T) {
		err := validateStacksProject(t, stores, manifest(`!store missing/ssm dev vpc vpc_id | default "x"`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the store 'missing/ssm'")
	})

	t.Run("defined store passes", func(t *testing.T) {
		require.NoError(t, validateStacksProject(t, stores, manifest("!store prod/ssm dev vpc vpc_id")))
	})

	t.Run("templated store name is not checked", func(t *testing.T) {
		require.NoError(t, validateStacksProject(t, stores, manifest(`'!store {{ .vars.stage }}/ssm dev vpc vpc_id'`)))
	})
}

func TestValidateStacks_StoreReferencesDelimitersAndEditions(t *testing.T) {
	manifest := func(value string) string {
		return "vars:\n  stage: dev\ncomponents:\n  terraform:\n    app:\n      vars:\n        value: " + value + "\n"
	}

	t.Run("custom delimiters defer a templated store name", func(t *testing.T) {
		extra := "templates:\n  settings:\n    delimiters: [\"[[\", \"]]\"]\n"
		require.NoError(t, validateStacksProject(t, extra, manifest(`!store "[[ .vars.stage ]]/ssm dev vpc vpc_id"`)))
	})

	t.Run("custom delimiters still reject a literal undefined store", func(t *testing.T) {
		extra := "templates:\n  settings:\n    delimiters: [\"[[\", \"]]\"]\n"
		require.Error(t, validateStacksProject(t, extra, manifest("!store missing/ssm dev vpc vpc_id")))
	})

	t.Run("quoted string is literal data with explicit tags", func(t *testing.T) {
		require.NoError(t, validateStacksProject(t, "", manifest("'!store missing/ssm dev vpc vpc_id'")))
	})

	t.Run("quoted string is a function in a legacy edition", func(t *testing.T) {
		err := validateStacksProject(t, "edition: \"2026-10-19\"\n", manifest("'!store missing/ssm dev vpc vpc_id'"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "the store 'missing/ssm'")
	})
}

func TestStoreNameFromFunction_PlainStringsDisabled(t *testing.T) {
	function, store := storeNameFromFunction("!store prod/ssm dev vpc vpc_id", false)
	assert.Empty(t, function)
	assert.Empty(t, store)
	function, store = storeNameFromFunction(yamlsource.Source{Tag: "!store", Argument: "prod/ssm dev vpc vpc_id"}.Encode(), false)
	assert.Equal(t, "!store", function)
	assert.Equal(t, "prod/ssm", store)
}

func TestStoreNameFromFunction(t *testing.T) {
	tests := []struct {
		name         string
		value        string
		wantFunction string
		wantStore    string
	}{
		{name: "store", value: "!store prod/ssm dev vpc vpc_id", wantFunction: "!store", wantStore: "prod/ssm"},
		{name: "store.get", value: "!store.get prod/ssm /key", wantFunction: "!store.get", wantStore: "prod/ssm"},
		{name: "plain string", value: "hello", wantFunction: "", wantStore: ""},
		{name: "other function", value: "!env HOME", wantFunction: "", wantStore: ""},
		{name: "unparseable arguments", value: `!store "unterminated`, wantFunction: "", wantStore: ""},
		{name: "unparseable store.get arguments", value: `!store.get "unterminated`, wantFunction: "", wantStore: ""},
		{name: "encoded store source", value: yamlsource.Source{Tag: "!store", Argument: "prod/ssm dev vpc vpc_id"}.Encode(), wantFunction: "!store", wantStore: "prod/ssm"},
		{name: "encoded store.get source", value: yamlsource.Source{Tag: "!store.get", Argument: "prod/ssm /key"}.Encode(), wantFunction: "!store.get", wantStore: "prod/ssm"},
		{name: "encoded other source", value: yamlsource.Source{Tag: "!env", Argument: "HOME"}.Encode(), wantFunction: "", wantStore: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			function, store := storeNameFromFunction(tt.value, true)
			assert.Equal(t, tt.wantFunction, function)
			assert.Equal(t, tt.wantStore, store)
		})
	}
}

func TestReferenceChecker_Unresolved(t *testing.T) {
	encoded := yamlsource.Source{Tag: "!env", Argument: "DEP_TARGET"}.Encode()

	tests := []struct {
		name         string
		plainStrings bool
		value        string
		want         bool
	}{
		{name: "literal", value: "vpc", want: false},
		{name: "template", value: "{{ .vars.target }}", want: true},
		{name: "encoded YAML function", value: encoded, want: true},
		{name: "plain function string when dispatched", plainStrings: true, value: "!env DEP_TARGET", want: true},
		{name: "plain function string when not dispatched", value: "!env DEP_TARGET", want: false},
		{name: "plain unknown function string is a literal", plainStrings: true, value: "!notafunction", want: false},
		{name: "bare function name without the tag prefix is a literal", plainStrings: true, value: "env", want: false},
		{name: "plain unknown function string with arguments is a literal", plainStrings: true, value: "!notafunction vpc", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &referenceChecker{leftDelim: "{{", plainStrings: tt.plainStrings}
			assert.Equal(t, tt.want, c.unresolved(tt.value))
		})
	}
}
