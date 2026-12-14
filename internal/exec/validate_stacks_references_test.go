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
			function, store := storeNameFromFunction(tt.value)
			assert.Equal(t, tt.wantFunction, function)
			assert.Equal(t, tt.wantStore, store)
		})
	}
}
