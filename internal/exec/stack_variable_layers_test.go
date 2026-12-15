package exec

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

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

func TestInheritedVariableIncludeIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, manifestName, layers, pattern, template, staticName, runtimeName string
	}{
		{"pattern", "", "[!include ./inputs.yaml]", "{stage}", "", "", "prod"},
		{"template", "", "[!include ./inputs.yaml]", "", "{{ .vars.stage }}", "", "prod"},
		{"explicit name", "name: explicit\n", "[!include ./inputs.yaml]", "{stage}", "", "explicit", "explicit"},
		{"later assignment", "", "[!include ./inputs.yaml, {stage: canary}]", "{stage}", "", "canary", "canary"},
		{"known piped index", "", "[!include ./inputs.yaml, {stage: canary}]", "", `{{ "stage" | index .vars }}`, "canary", "canary"},
		{"unknown piped index", "", "[!include ./inputs.yaml, {stage: canary}]", "", `{{ if "region" | index .vars }}prod{{ else }}fallback{{ end }}`, "", "prod"},
		{"unrelated assignment", "", "[!include ./inputs.yaml, {region: us}]", "{stage}", "", "", "prod"},
		{"constant template", "", "[!include ./inputs.yaml]", "", "constant", "constant", "constant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "physical.yaml")
			manifest := fmt.Sprintf("%svars: {stage: dev}\ncomponents:\n  terraform:\n    app:\n      vars: %s\n", tc.manifestName, tc.layers)
			require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
			config := &schema.AtmosConfiguration{BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
			config.Stacks.NamePattern, config.Stacks.NameTemplate = tc.pattern, tc.template
			describe := func(static bool) (map[string]any, error) {
				return ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil,
					false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: static})
			}
			// Static inspection has no input file from which it could learn stage.
			stacks, err := describe(true)
			if tc.staticName == "" {
				require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation, "uncertain identity, got stacks %v", slices.Sorted(maps.Keys(stacks)))
			} else {
				require.NoError(t, err)
				require.Contains(t, stacks, tc.staticName)
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "inputs.yaml"), []byte("stage: prod\nregion: west\n"), 0o600))
			stacks, err = describe(false)
			require.NoError(t, err)
			require.Contains(t, stacks, tc.runtimeName)
			require.NotContains(t, stacks, "dev")
		})
	}
}

func TestDeferredVariableIncludeObjectInheritance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "physical.yaml")
	const manifest = `vars: {config: {old: true}, region: inherited}
components:
  terraform:
    app:
      vars: [!include ./inputs.yaml, {config: {new: true}}]
`
	require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
	config := &schema.AtmosConfiguration{BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
	describe := func(template string, static bool) (map[string]any, error) {
		config.Stacks.NameTemplate = template
		return ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil, false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: static})
	}
	checkObject := func(t *testing.T, static bool) {
		t.Helper()
		stacks, err := describe("constant", static)
		require.NoError(t, err)
		component := stacks["constant"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
		vars := component["vars"].(map[string]any)
		require.Equal(t, map[string]any{"old": true, "new": true}, vars["config"])
	}

	t.Run("static known object", func(t *testing.T) { checkObject(t, true) })
	t.Run("static unresolved region", func(t *testing.T) {
		_, err := describe("{{ .vars.region }}", true)
		require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
	})

	const inputs = "config: {onlyInInclude: true}\nregion: west\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "inputs.yaml"), []byte(inputs), 0o600))
	t.Run("runtime known object", func(t *testing.T) { checkObject(t, false) })
	t.Run("runtime included region", func(t *testing.T) {
		stacks, err := describe("{{ .vars.region }}", false)
		require.NoError(t, err)
		require.Contains(t, stacks, "west")
	})
}

// A deferred include may add keys even if the component inherits no variables.
func TestDeferredVariableMapTemplate(t *testing.T) {
	const conditional = `{{ if index .vars "stage" }}prod{{ else }}fallback{{ end }}`
	for _, tc := range []struct {
		name, manifestName, template, later, staticName, runtimeName string
	}{
		{"index", "", conditional, "", "", "prod"},
		{"length", "", "{{ len .vars }}", "", "", "1"},
		{"unrelated key", "", conditional, ", {zone: west}", "", "prod"},
		{"known index", "", `{{ index .vars "stage" }}`, ", {stage: canary}", "canary", "canary"},
		{"known field", "", "{{ .vars.stage }}", ", {stage: canary}", "canary", "canary"},
		{"explicit name", "name: explicit\n", conditional, "", "explicit", "explicit"},
		{"constant", "", "constant", "", "constant", "constant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "physical.yaml")
			manifest := tc.manifestName + "components:\n  terraform:\n    app:\n      vars: [!include ./inputs.yaml" + tc.later + "]\n"
			require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
			config := &schema.AtmosConfiguration{BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
			config.Stacks.NameTemplate = tc.template
			describe := func(static bool) (map[string]any, error) {
				return ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil,
					false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: static})
			}
			stacks, err := describe(true)
			if tc.staticName == "" {
				require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation, "uncertain identity, got stacks %v", slices.Sorted(maps.Keys(stacks)))
			} else {
				require.NoError(t, err)
				component := stacks[tc.staticName].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
				wantVars := map[string]any{}
				if tc.later != "" {
					wantVars["stage"] = "canary"
				}
				require.Equal(t, wantVars, component["vars"])
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "inputs.yaml"), []byte("stage: prod\n"), 0o600))
			stacks, err = describe(false)
			require.NoError(t, err)
			require.Contains(t, stacks, tc.runtimeName)
		})
	}
}

func TestDeferredVariableMapTypeFilter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "physical.yaml")
	const manifest = `components:
  terraform:
    app:
      vars: {stage: dev}
  packer:
    image:
      vars: [!include ./absent.yaml]
`
	require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
	config := &schema.AtmosConfiguration{BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
	config.Stacks.NameTemplate = `{{ if index .vars "stage" }}dev{{ else }}fallback{{ end }}`
	stacks, err := ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil,
		false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: true})
	require.NoError(t, err)
	require.Contains(t, stacks, "dev")

	config.DeferStackIncludes = true
	docs, _, _, _, err := processYAMLConfigFilesWithOptions(config, dir, "", "", "", "", []string{path}, false, false, false,
		&StackLoadOptions{SkipTemplates: true, StaticOnly: true})
	require.NoError(t, err)
	require.Len(t, docs, 1)
	var serialized struct {
		Components struct {
			Packer map[string]struct{ Vars map[string]any }
		}
	}
	require.NoError(t, yaml.Unmarshal([]byte(docs[0].YAML), &serialized))
	require.Contains(t, serialized.Components.Packer, "image")
	require.Equal(t, map[string]any{}, serialized.Components.Packer["image"].Vars)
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
	_, errRange := jsonSchemaInstance(map[string]any{"values": []any{scalar.Number("1e1000001")}})
	require.ErrorIs(t, errRange, errUtils.ErrValidation)
	require.NoError(t, processNullKeyManifest(t, "components:\n  terraform:\n    vpc:\n      vars:\n        big: !!float 1e500\n"))
	// The two values round to the same binary float; schema validation must
	// still reject the lower value when an exact lower bound is declared.
	const name = "numbers.json"
	schemaText := `{"type":"number","minimum":123456789012345678901234567890123456789}`
	ok, err := ValidateWithJsonSchema(scalar.Number("123456789012345678901234567890123456788"), name, schemaText)
	require.Error(t, err)
	require.False(t, ok)
}

func TestInheritedVariableIncludeNamingDelimiterEdition(t *testing.T) {
	for _, tc := range []struct {
		name, edition, source, staticName, runtimeName string
	}{
		{name: "known custom key", source: `[[ .vars.stage ]]`, staticName: "canary", runtimeName: "canary"},
		{name: "unknown custom key", source: `[[ if "region" | index .vars ]][[ .vars.region ]][[ else ]]fallback[[ end ]]`, runtimeName: "west"},
		{name: "old pin keeps brace naming", edition: "2026-12-12", source: `{{ .vars.stage }}-legacy`, staticName: "canary-legacy", runtimeName: "canary-legacy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "physical.yaml")
			const manifest = "vars: {stage: inherited}\ncomponents:\n  terraform:\n    app:\n      vars: [!include ./inputs.yaml, {stage: canary}]\n"
			require.NoError(t, os.WriteFile(path, []byte(manifest), 0o600))
			config := &schema.AtmosConfiguration{Edition: tc.edition, BasePath: dir, StacksBaseAbsolutePath: dir, StackConfigFilesAbsolutePaths: []string{path}}
			config.Stacks.NameTemplate = tc.source
			config.Templates.Settings.Delimiters = []string{"[[", "]]"}
			describe := func(static bool) (map[string]any, error) {
				return ExecuteDescribeStacksWithOptions(config, "", nil, []string{"terraform"}, nil, false, false, false, false, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: static})
			}
			stacks, err := describe(true)
			if tc.staticName == "" {
				require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
			} else {
				require.NoError(t, err)
				require.Contains(t, stacks, tc.staticName)
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "inputs.yaml"), []byte("stage: prod\nregion: west\n"), 0o600))
			stacks, err = describe(false)
			require.NoError(t, err)
			require.Contains(t, stacks, tc.runtimeName)
		})
	}
}
