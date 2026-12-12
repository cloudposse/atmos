package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

func TestNormalizeVariableLayers(t *testing.T) {
	for _, kind := range []string{"terraform", "packer"} {
		component := map[string]any{"vars": []any{
			map[string]any{"config": map[string]any{"old": true}, "keep": 0, "list": []any{"old"}},
			map[string]any{"config": map[string]any{"new": true}, "list": []any{}, "empty": nil},
		}}
		manifest := map[string]any{"components": map[string]any{kind: map[string]any{"app": component, "existing": map[string]any{"vars": map[string]any{}}}}}
		_, err := normalizeVariableLayers(manifest, "dev.yaml", nil)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"config": map[string]any{"new": true}, "keep": 0, "list": []any{}, "empty": nil}, component["vars"])
		component["vars"] = []any{map[string]any{}, "invalid"}
		_, err = normalizeVariableLayers(manifest, "dev.yaml", nil)
		require.ErrorContains(t, err, "dev.yaml: components."+kind+".app.vars[1]")
	}
}

func TestStaticVariableIncludeLayers(t *testing.T) {
	for _, edition := range []string{"2026-10-19", "2026-10-20"} {
		t.Run(edition, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "dev.yaml")
			manifest := "name: dev\ncomponents:\n  terraform:\n    app:\n      backend_type: local\n      vars: [{key: before}, !include ./inputs.yaml, {later: after}]\n"
			require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
			config := &schema.AtmosConfiguration{Edition: edition, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
			// Static consumers must work even when the input file does not exist.
			stacks, err := ExecuteDescribeStacksWithOptions(config, "dev", nil, nil, nil,
				false, false, false, true, nil, nil, false, DescribeStacksErrorOptions{StaticOnly: true})
			require.NoError(t, err)
			componentVars := func(stack map[string]any) any {
				return stack["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)["vars"]
			}
			require.Equal(t, "after", componentVars(stacks["dev"].(map[string]any)).(map[string]any)["later"])
			config.DeferStackIncludes = true
			result, err := ProcessYAMLConfigFileWithOptions(config, dir, path, StackLoadOptions{StaticOnly: true, SkipTemplates: true})
			require.NoError(t, err)
			raw := componentVars(result.StackConfig).([]any)
			require.Len(t, raw, 3)
			require.Equal(t, "!include ./inputs.yaml", yamlsource.Expression(raw[1].(string)))
			projected := componentVars(result.DeepMergedConfig).(map[string]any)
			require.Equal(t, raw[1], projected["key"])
			require.Equal(t, "after", projected["later"])

			config.DeferStackIncludes = false
			input := filepath.Join(dir, "inputs.yaml")
			require.NoError(t, os.WriteFile(input, []byte("key: included\nadded: true\n"), 0o600))
			resolved, err := ProcessYAMLConfigFileWithOptions(config, dir, path, StackLoadOptions{})
			require.NoError(t, err)
			require.Equal(t, map[string]any{"key": "included", "later": "after", "added": true}, componentVars(resolved.DeepMergedConfig))
		})
	}
}

func TestStaticVariableLayersRejectLiteralStrings(t *testing.T) {
	config := &schema.AtmosConfiguration{DeferStackIncludes: true}
	for _, layer := range []string{"invalid", "!include ./quoted.yaml", "!include.raw ./raw.txt"} {
		_, _, err := mergeVariableLayers([]any{layer}, "dev.yaml", "packer", "app", config)
		require.ErrorIs(t, err, errUtils.ErrInvalidVarsSection)
	}
	dir := t.TempDir()
	manifest := filepath.Join(dir, "dev.yaml")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "list.yaml"), []byte("[one, two]\n"), 0o600))
	require.NoError(t, os.WriteFile(manifest, []byte("components:\n  packer:\n    app:\n      vars: [!include ./list.yaml]\n"), 0o600))
	_, err := ProcessYAMLConfigFileWithOptions(&schema.AtmosConfiguration{}, dir, manifest, StackLoadOptions{})
	require.ErrorIs(t, err, errUtils.ErrInvalidVarsSection)
}

func TestValidateVariableNumbers(t *testing.T) {
	require.NoError(t, processNullKeyManifest(t, "components:\n  terraform:\n    vpc:\n      vars:\n        big: !!float 1e500\n"))
	// The two values round to the same binary float; schema validation must
	// still reject the lower value when an exact lower bound is declared.
	const name = "numbers.json"
	schemaText := `{"type":"number","minimum":123456789012345678901234567890123456789}`
	ok, err := ValidateWithJsonSchema(scalar.Number("123456789012345678901234567890123456788"), name, schemaText)
	require.Error(t, err)
	require.False(t, ok)
}
