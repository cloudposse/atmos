package exec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	iolib "github.com/cloudposse/atmos/pkg/io"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

func TestTypedStackVariableBindings(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"adapter": {Enabled: true}}
	binding := map[string]any{"name": "flag", "type": `"bool"`}
	result := &ComponentProcessorResult{ComponentSettings: map[string]any{"configuration": map[string]any{
		"provider": "adapter", "stack_variable_inputs": map[string]any{"enabled": binding},
	}}}
	opts := &ComponentProcessorOptions{ComponentType: "terraform", GlobalVars: map[string]any{"flag": "invalid"}}
	_, err := providerInputVars(config, opts, result, result.ComponentSettings)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	result.ComponentVars = map[string]any{"enabled": true}
	inputs, err := providerInputVars(config, opts, result, result.ComponentSettings)
	require.NoError(t, err)
	require.NotContains(t, inputs.values, "enabled")

	result.ComponentVars = nil
	value := (yamlsource.Source{Tag: "!env", Argument: "ATMOS_BINDING_TEST"}).Encode()
	opts.GlobalVars["flag"] = value
	inputs, err = providerInputVars(config, opts, result, result.ComponentSettings)
	require.NoError(t, err)
	require.Equal(t, value, inputs.values["enabled"])
	info := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{"vars": inputs.values}, DeferredMergeContexts: ComponentDeferredContexts{"vars": &m.DeferredMergeContext{FieldConversions: inputs.conversions}}}
	_, finish := prepareConfigurationValues(config, info, nil, nil)
	require.NoError(t, finish())
	require.Equal(t, value, inputs.values["enabled"])
	t.Setenv("ATMOS_BINDING_TEST", "false")
	info.ComponentSection, err = ProcessCustomYamlTags(config, info.ComponentSection, "prod", nil, info)
	require.NoError(t, err)
	require.Equal(t, "false", info.ComponentSection["vars"].(map[string]any)["enabled"])
	require.NoError(t, finish())
	require.Equal(t, false, info.ComponentSection["vars"].(map[string]any)["enabled"])
}

func TestBoundObjectDefaults(t *testing.T) {
	constraint := `object({region=optional(string,"us-east-1")})`
	for _, tc := range []struct {
		input map[string]any
		want  string
	}{
		{map[string]any{}, "us-east-1"},
		{map[string]any{"region": nil}, "us-east-1"},
		{map[string]any{"region": "us-west-2"}, "us-west-2"},
	} {
		got, err := convertBoundInput(tc.input, `["object",{"region":"string"},["region"]]`, constraint, nil)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"region": tc.want}, got)
	}
}

func TestSelectPhysicalHCLManifest(t *testing.T) {
	root, err := filepath.Abs("testdata/native-hcl")
	require.NoError(t, err)
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: root, StackConfigFilesAbsolutePaths: []string{filepath.Join(root, "environments.atmos.hcl")}}
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{"environments#dev-stack", []string{"dev-stack"}},
		{"environments", []string{"dev-stack", "staging-stack"}},
		{"dev-stack", []string{"dev-stack"}},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			got, err := ExecuteDescribeStacksWithEvalSections(config, tc.filter, nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: true}, nil)
			require.NoError(t, err)
			require.Len(t, got, len(tc.want))
			for _, name := range tc.want {
				require.Contains(t, got, name)
			}
		})
	}
}

func bindingTestConfig(t *testing.T, manifest string) schema.AtmosConfiguration {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	require.NoError(t, os.Mkdir("stacks", 0o700))
	require.NoError(t, os.MkdirAll("components/terraform/app", 0o700))
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*"]
components:
  terraform:
    base_path: components/terraform
`), 0o600))
	require.NoError(t, os.WriteFile("stacks/prod.yaml", []byte(manifest), 0o600))
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	config.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"adapter": {Enabled: true}}
	ClearFindStacksMapCache()
	t.Cleanup(ClearFindStacksMapCache)
	return config
}

func TestStackVariableTypeAfterEvaluation(t *testing.T) {
	t.Setenv("ATMOS_BINDING_TEST", "false")
	config := bindingTestConfig(t, `name: prod
vars:
  flag: !env ATMOS_BINDING_TEST
components:
  terraform:
    app:
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled:
              name: flag
              type: '"bool"'
`)
	info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, false, info.ComponentVarsSection["enabled"])
	stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, false, app["vars"].(map[string]any)["enabled"])
}

func TestInheritedAdapterBindingsWithCustomDelimiters(t *testing.T) {
	config := bindingTestConfig(t, `name: prod
vars:
  flag: '[[ .locals.feature ]]'
  unchanged: 'false'
  local_flag: 'true'
locals:
  feature: 'true'
components:
  terraform:
    base:
      metadata:
        type: abstract
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled: {name: flag, type: '"bool"'}
            other: {name: unchanged, type: '"bool"'}
    app:
      metadata:
        inherits: [base]
    specialized:
      metadata:
        inherits: [base]
      settings:
        configuration:
          stack_variable_inputs:
            other: {name: local_flag}
`)
	config.Templates.Settings.Enabled = true
	config.Templates.Settings.Delimiters = []string{"[[", "]]"}
	stacks, err := ExecuteDescribeStacks(&config, "prod", []string{"app", "specialized"}, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	components := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)
	require.Equal(t, map[string]any{"enabled": true, "other": false}, components["app"].(map[string]any)["vars"])
	require.Equal(t, map[string]any{"enabled": true, "other": true}, components["specialized"].(map[string]any)["vars"])
}

func TestDescribeStacksMasksTypedSecretBinding(t *testing.T) {
	require.NoError(t, iolib.Initialize())
	t.Setenv("TYPED_PUBLIC_FLAG", "false")
	config := bindingTestConfig(t, `name: prod
vars:
  payload:
    enabled: !env TYPED_PUBLIC_FLAG
    pins: [!secret FEATURE_FLAG, "7"]
  flag: !secret FEATURE_FLAG
components:
  terraform:
    app:
      secrets:
        vars:
          FEATURE_FLAG: {store: missing-store}
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled: {name: flag, type: '"bool"'}
            config: {name: payload, type: '["object",{"enabled":"bool","pins":["list","number"]}]'}
`)
	stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, iolib.GetContext().Masker().Replacement(), app["vars"].(map[string]any)["enabled"])
	require.Equal(t, map[string]any{
		"enabled": false,
		"pins":    []any{iolib.GetContext().Masker().Replacement(), json.Number("7")},
	}, app["vars"].(map[string]any)["config"])
}

func TestBoundTemplateUsesComponentDelimiterOverride(t *testing.T) {
	config := bindingTestConfig(t, `name: prod
vars:
  flag: '[[ eq .component "app" ]]'
components:
  terraform:
    app:
      settings:
        templates:
          settings:
            delimiters: ['[[', ']]']
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled: {name: flag, type: '"bool"'}
`)
	config.Templates.Settings.Enabled = true
	stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, true, app["vars"].(map[string]any)["enabled"])
}

func TestBoundSecretConversionDistinguishesRealValues(t *testing.T) {
	mask := iolib.GetContext().Masker().Replacement()
	bound := stackInputType{key: "enabled", name: "flag", encodedType: `"bool"`}
	secret := bound.afterEvaluation(yamlsource.Source{Tag: "!secret", Argument: "FEATURE_FLAG"}.Encode(), delimiters.Default())
	value, err := secret("false", false)
	require.NoError(t, err)
	require.Equal(t, false, value)
	_, err = secret("invalid", false)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)

	env := bound.afterEvaluation(yamlsource.Source{Tag: "!env", Argument: "FEATURE_FLAG"}.Encode(), delimiters.Default())
	_, err = env(mask, true)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig, "a real environment value matching the mask must still be converted")

	mixed := stackInputType{encodedType: `["object",{"password":"number","flag":"bool"}]`}
	authored := map[string]any{"password": "!secret PASS", "flag": "!env FLAG"}
	_, err = mixed.afterEvaluation(authored, delimiters.Default())(map[string]any{"password": mask, "flag": mask}, true)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig, "a masked sibling must not exempt the non-secret flag")
}

func TestPartiallyMaskedObjectConversion(t *testing.T) {
	mask := iolib.GetContext().Masker().Replacement()
	bound := stackInputType{
		encodedType: `["object",{"token":"string","enabled":"bool","region":"string"},["region"]]`,
		constraint:  `object({token=string,enabled=bool,region=optional(string,"us-east-1")})`,
	}
	convert := bound.afterEvaluation(map[string]any{"token": "!secret TOKEN", "enabled": "false"}, delimiters.Default())
	input := map[string]any{"token": mask, "enabled": "false"}
	got, err := convert(input, true)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"token": mask, "enabled": false, "region": "us-east-1"}, got)
	input["enabled"] = "invalid"
	_, err = convert(input, true)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
}

func TestMaskedBooleanListValidatesOtherElements(t *testing.T) {
	mask := iolib.GetContext().Masker().Replacement()
	bound := stackInputType{encodedType: `["list","bool"]`}
	secret := yamlsource.Source{Tag: "!secret", Argument: "FLAG"}.Encode()
	for _, source := range [][]any{{secret, "false"}, {"!unset", secret, "false"}} {
		convert := bound.afterEvaluation(source, delimiters.Default())
		input := []any{mask, "false"}
		got, err := convert(input, true)
		require.NoError(t, err)
		require.Equal(t, []any{mask, false}, got)
		input[1] = mask
		_, err = convert(input, true)
		require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	}
}

func TestDescribeStacksMasksListBindingAfterUnset(t *testing.T) {
	for _, edition := range []string{"2026-10-19", "2026-10-20"} {
		t.Run(edition, func(t *testing.T) {
			config := bindingTestConfig(t, `name: prod
vars:
  flags:
    - !unset
    - !secret FEATURE_FLAG
    - "false"
components:
  terraform:
    app:
      secrets:
        vars:
          FEATURE_FLAG: {store: missing-store}
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled: {name: flags, type: '["list","bool"]'}
`)
			config.Edition = edition
			stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
			require.NoError(t, err)
			app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
			require.Equal(t, []any{iolib.GetContext().Masker().Replacement(), false}, app["vars"].(map[string]any)["enabled"])
		})
	}
}

func TestPartialObjectBindingConvertsOnlyInheritedFields(t *testing.T) {
	t.Setenv("ATMOS_OBJECT_FLAG", "false")
	config := bindingTestConfig(t, `name: prod
vars:
  payload:
    nested:
      enabled: !env ATMOS_OBJECT_FLAG
      replacement: true
    region: us-east-1
components:
  terraform:
    app:
      vars:
        config:
          nested:
            replacement: component-authored
          region: us-west-2
          extra: "007"
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            config:
              name: payload
              type: '["object",{"nested":["object",{"enabled":"bool","replacement":"bool"}],"region":"string"}]'
`)
	info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.NoError(t, err)
	want := map[string]any{"nested": map[string]any{"enabled": false, "replacement": "component-authored"}, "region": "us-west-2", "extra": "007"}
	require.Equal(t, want, info.ComponentVarsSection["config"])
	stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, want, app["vars"].(map[string]any)["config"])
}

func TestImmediateObjectBindingOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, payload, override string
		want                    map[string]any
	}{
		{"partial", "{enabled: 'false', replacement: invalid}", "{replacement: authored}", map[string]any{"enabled": false, "replacement": "authored"}},
		{"full", "{enabled: invalid, replacement: invalid}", "{enabled: authored, replacement: authored}", map[string]any{"enabled": "authored", "replacement": "authored"}},
		{"component supplies missing field", "{enabled: 'false'}", "{replacement: authored}", map[string]any{"enabled": false, "replacement": "authored"}},
		{"invalid survivor", "{enabled: invalid, replacement: invalid}", "{replacement: authored}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := bindingTestConfig(t, `name: prod
vars:
  payload: `+tc.payload+`
components:
  terraform:
    app:
      vars:
        config: `+tc.override+`
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            config: {name: payload, type: '["object",{"enabled":"bool","replacement":"bool"}]'}
`)
			info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
			if tc.want == nil {
				require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, info.ComponentVarsSection["config"])
			stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
			require.NoError(t, err)
			app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
			require.Equal(t, tc.want, app["vars"].(map[string]any)["config"])
		})
	}
}

func TestDeferredMapBindingHonorsUnset(t *testing.T) {
	t.Setenv("ATMOS_DEFERRED_FLAG", "false")
	config := bindingTestConfig(t, `name: prod
vars:
  payload: {enabled: !env ATMOS_DEFERRED_FLAG, extra: true}
components:
  terraform:
    app:
      vars:
        config: {extra: !unset '', explicit_null: null}
        options: {required: authored, extra: !unset ''}
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            config: {name: payload, type: '["map","bool"]'}
            options: {name: payload, type: '["object",{"enabled":"bool","required":"string","extra":"bool"}]'}
`)
	info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.NoError(t, err)
	wantMap := map[string]any{"enabled": false, "explicit_null": nil}
	wantObject := map[string]any{"enabled": false, "required": "authored"}
	require.Equal(t, wantMap, info.ComponentVarsSection["config"])
	require.Equal(t, wantObject, info.ComponentVarsSection["options"])
	stacks, err := ExecuteDescribeStacks(&config, "prod", nil, nil, []string{"vars"}, false, true, true, false, nil, nil)
	require.NoError(t, err)
	app := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, wantMap, app["vars"].(map[string]any)["config"])
	require.Equal(t, wantObject, app["vars"].(map[string]any)["options"])
}

func TestDeferredBindingKeepsOptionalDefaultsAfterOverride(t *testing.T) {
	config := bindingTestConfig(t, `name: prod
vars:
  payload: {enabled: !env TEST_BOUND_FLAG}
components:
  terraform:
    app:
      vars:
        options: {enabled: true}
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            options: {name: payload, type: '["object",{"enabled":"bool","region":"string"},["region"]]', type_constraint: 'object({enabled=bool,region=optional(string,"east")})'}
`)
	t.Setenv("TEST_BOUND_FLAG", "false")
	info, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"enabled": true, "region": "east"}, info.ComponentVarsSection["options"])
}

func TestExplicitLiteralBangBindingIsTypeChecked(t *testing.T) {
	config := bindingTestConfig(t, `name: prod
vars:
  flag: "!env TEST_BOUND_FLAG"
components:
  terraform:
    app:
      settings:
        configuration:
          provider: adapter
          stack_variable_inputs:
            enabled: {name: flag, type: '"bool"'}
`)
	config.Edition = ""
	_, err := ProcessStacks(&config, schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "prod", ComponentType: "terraform"}, true, true, true, nil, nil)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
}

func TestHCLManifestPreservesLiteralIndexedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "base.atmos.hcl")
	require.NoError(t, os.WriteFile(path, []byte(`vars = { payload = { steps = ["a"], "steps[0]" = "b" } }`), 0o600))
	inputs, err := expandManifestInputs([]string{path}, false, false, nil)
	require.NoError(t, err)
	for _, opts := range []*StackLoadOptions{nil, inputs[0].options(nil)} {
		text, _, err := manifestSource(path, true, opts)
		require.NoError(t, err)
		require.Contains(t, text, "steps[0]")
	}
}
