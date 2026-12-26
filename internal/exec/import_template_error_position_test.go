package exec

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/starlarksource"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// loadStackWithImportedTemplate writes a stack manifest that imports catalog/tmpl.yaml.tmpl with the given import
// context, loads it like stack processing does, and returns the error.
func loadStackWithImportedTemplate(t *testing.T, importContext, template string) error {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "catalog"), 0o755))
	stack := "import:\n  - path: catalog/tmpl.yaml.tmpl\n    context:\n" + importContext
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dev.yaml"), []byte(stack), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog", "tmpl.yaml.tmpl"), []byte(template), 0o600))

	_, err := ProcessYAMLConfigFile(
		&schema.AtmosConfiguration{}, dir, filepath.Join(dir, "dev.yaml"), map[string]map[string]any{}, nil,
		false, false, false, false, nil, nil, nil, nil, "",
	)
	return err
}

// TestImportTemplateErrorPositionPointsAtSourceFile reproduces the position bug found on issue #1688: with an import
// context, the template is parsed as YAML and re-serialized before rendering (keys sorted, comments dropped), and the
// error position referred to that re-serialized text instead of the user's file.
func TestImportTemplateErrorPositionPointsAtSourceFile(t *testing.T) {
	// The failing action is on line 2. After re-serialization `components:` sorts above `import:`, which moved it
	// to line 9.
	template := `import:
  - path: 'catalog/mixins/{{ .monitoring_stage | default "production" }}'
components:
  terraform:
    monitoring:
      metadata:
        component: mock
      vars:
        type: "{{ .monitoring_type }}"
`
	err := loadStackWithImportedTemplate(t, "      monitoring_type: wms\n", template)

	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	msg := err.Error()
	assert.Contains(t, msg, `catalog/tmpl.yaml.tmpl:2:`, "the position must point at the source line of the failing action")
	assert.NotContains(t, msg, `catalog/tmpl.yaml.tmpl:9:`, "the re-serialized position must not be reported")
	assert.Contains(t, msg, `map has no entry for key "monitoring_stage"`)
}

// TestImportTemplateErrorPositionUnchangedWithoutReserialization verifies that a template that is not valid YAML before
// rendering skips the YAML pre-pass, so text/template already reports the source position and it is kept as-is.
func TestImportTemplateErrorPositionUnchangedWithoutReserialization(t *testing.T) {
	template := `components:
  terraform:
{{- range $n := list .name }}
    "app/{{ $n }}":
      vars:
        name: "{{ $n }}"
        # subnet: '{{ $.subnet_name }}'
{{- end }}
`
	err := loadStackWithImportedTemplate(t, "      name: blue\n", template)

	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	assert.Contains(t, err.Error(), `catalog/tmpl.yaml.tmpl:7:23:`, "line 7 holds the commented-out action")
	assert.Contains(t, err.Error(), `map has no entry for key "subnet_name"`)
}

// TestImportTemplateErrorPositionNotAttributedToDroppedComment verifies that an action in the template is attributed
// to its own line, not to an identical action in a YAML comment, which the pre-pass dropped and never evaluated.
func TestImportTemplateErrorPositionNotAttributedToDroppedComment(t *testing.T) {
	template := `# old: '{{ .missing }}'
value: '{{ .payload }}'
other: '{{ .missing }}'
`
	err := loadStackWithImportedTemplate(t, "      payload: literal\n", template)

	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	msg := err.Error()
	assert.NotContains(t, msg, `catalog/tmpl.yaml.tmpl:1:`, "the dropped comment on line 1 is not reported")
	assert.Contains(t, msg, `map has no entry for key "missing"`)
}

// TestImportTemplateErrorPositionNotAttributedToProtectedAuthEnv verifies that an action in the template is not
// attributed to an identical action in auth identity env, which protection keeps out of rendering.
func TestImportTemplateErrorPositionNotAttributedToProtectedAuthEnv(t *testing.T) {
	template := `auth:
  identities:
    service:
      kind: aws/assume-role
      spec:
        env:
          TOKEN: '{{ .missing }}'
value: '{{ .payload }}'
other: '{{ .missing }}'
`
	err := loadStackWithImportedTemplate(t, "      payload: literal\n", template)

	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	msg := err.Error()
	assert.NotContains(t, msg, `catalog/tmpl.yaml.tmpl:7:`, "the protected TOKEN on line 7 is not reported")
	assert.Contains(t, msg, `map has no entry for key "missing"`)
}

// TestImportContextValueWithTemplateIsDeferred verifies that an import context value that is itself a template
// (referring to vars that exist only in the importing stack) is not executed against the child's narrow context.
func TestImportContextValueWithTemplateIsDeferred(t *testing.T) {
	template := `vars:
  domain: '{{ .cluster_domain }}'
`
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "catalog"), 0o755))
	stack := "import:\n  - path: catalog/tmpl.yaml.tmpl\n    context:\n      cluster_domain: '{{ .vars.root_domain }}'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dev.yaml"), []byte(stack), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog", "tmpl.yaml.tmpl"), []byte(template), 0o600))

	res, err := ProcessYAMLConfigFile(
		&schema.AtmosConfiguration{}, dir, filepath.Join(dir, "dev.yaml"), map[string]map[string]any{}, nil,
		false, false, false, false, nil, nil, nil, nil, "",
	)
	require.NoError(t, err)
	vars, _ := res.DeepMergedConfig["vars"].(map[string]any)
	assert.Equal(t, "{{ .vars.root_domain }}", vars["domain"], "the value is kept for the later pass with the full context")
}

// TestImportContextValueReferencingEarlierImportResolves verifies that a component gets the final value of an
// import context value that refers to vars of an earlier import, directly or through another templated var.
func TestImportContextValueReferencingEarlierImportResolves(t *testing.T) {
	const atmosYAML = `base_path: "."
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
templates:
  settings:
    enabled: true
    evaluations: 3
    sprig:
      enabled: true
`
	for name, tc := range map[string]struct {
		files map[string]string
		want  any
	}{
		"direct reference": {
			files: map[string]string{
				"stacks/catalog/vars.yaml": "vars:\n  root_domain: example.com\n",
				"stacks/main.yaml": "import:\n  - catalog/vars\n  - path: catalog/child.yaml.tmpl\n    context:\n" +
					"      payload: '{{ .vars.root_domain }}'\nvars:\n  stage: main\n",
			},
			want: "example.com",
		},
		"reference to a templated var": {
			files: map[string]string{
				"stacks/catalog/credentials.yaml": "vars:\n  node_secret: s3cr3t\n",
				"stacks/catalog/settings.yaml":    "vars:\n  cluster_nodes:\n    node1:\n      secret: '{{ .vars.node_secret }}'\n",
				"stacks/main.yaml": "import:\n  - catalog/credentials\n  - catalog/settings\n  - path: catalog/child.yaml.tmpl\n    context:\n" +
					"      payload: !template '{{ toJson .vars.cluster_nodes }}'\nvars:\n  stage: main\n",
			},
			want: map[string]any{"node1": map[string]any{"secret": "s3cr3t"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.files["atmos.yaml"] = atmosYAML
			tc.files["components/terraform/example/main.tf"] = ""
			tc.files["stacks/catalog/child.yaml.tmpl"] = "components:\n  terraform:\n    example:\n      vars:\n        value: '{{ .payload }}'\n"
			t.Chdir(writeStackFixture(t, tc.files))
			t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
			ClearFindStacksMapCache()
			t.Cleanup(ClearFindStacksMapCache)

			atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{ComponentFromArg: "example", Stack: "main"}, true)
			require.NoError(t, err)
			section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
				AtmosConfig: &atmosConfig, Component: "example", Stack: "main",
				ProcessTemplates: true, ProcessYamlFunctions: true,
			})
			require.NoError(t, err)
			vars, ok := section["vars"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tc.want, vars["value"])
		})
	}
}

// loadImportedStackErr loads a stack that imports catalog/tmpl.yaml.tmpl and returns the result and error.
func loadImportedStackErr(
	t *testing.T,
	atmosConfig *schema.AtmosConfiguration,
	importContext, template string,
) (*schema.StackManifestProcessingResult, error) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "catalog"), 0o755))
	stack := "import:\n  - path: catalog/tmpl.yaml.tmpl\n    context:\n" + importContext
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dev.yaml"), []byte(stack), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog", "tmpl.yaml.tmpl"), []byte(template), 0o600))

	return ProcessYAMLConfigFile(
		atmosConfig, dir, filepath.Join(dir, "dev.yaml"), map[string]map[string]any{}, nil,
		false, false, false, false, nil, nil, nil, nil, "",
	)
}

// loadImportedStack loads a stack that imports catalog/tmpl.yaml.tmpl and returns the merged manifest.
func loadImportedStack(
	t *testing.T,
	atmosConfig *schema.AtmosConfiguration,
	importContext, template string,
) *schema.StackManifestProcessingResult {
	t.Helper()
	res, err := loadImportedStackErr(t, atmosConfig, importContext, template)
	require.NoError(t, err)
	return res
}

func stackVars(t *testing.T, res *schema.StackManifestProcessingResult) map[string]any {
	t.Helper()
	vars, ok := res.DeepMergedConfig["vars"].(map[string]any)
	require.True(t, ok)
	return vars
}

// TestImportContextValueWithTemplateAndApostropheIsDeferred verifies that a deferred context value
// which contains an apostrophe survives the YAML round-trip instead of breaking the import.
func TestImportContextValueWithTemplateAndApostropheIsDeferred(t *testing.T) {
	template := `vars:
  label: '{{ .payload }}'
`
	importContext := "      payload: \"it's {{ .vars.root_domain }}\"\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	assert.Equal(t, "it's {{ .vars.root_domain }}", stackVars(t, res)["label"])
}

// TestImportContextValueWithTemplateResolvesWhenContextCan verifies that a nested template is
// rendered when every key it needs is already in the import context, including an apostrophe.
func TestImportContextValueWithTemplateResolvesWhenContextCan(t *testing.T) {
	template := `vars:
  label: '{{ .payload }}'
`
	context := "      payload: \"it's {{ .name }}\"\n      name: blue\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, context, template)
	assert.Equal(t, "it's blue", stackVars(t, res)["label"])
}

// TestImportContextSettingsToVarsChain verifies that an import context value which is a template
// of locals in the imported manifest still resolves, so a later vars template sees the value.
func TestImportContextSettingsToVarsChain(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	template := `locals:
  stage: dev
settings:
  label: '{{ .payload }}'
vars:
  label: '{{ .settings.label | upper }}'
`
	res := loadImportedStack(t, atmosConfig, "      payload: '{{ .locals.stage }}'\n", template)
	settings, ok := res.DeepMergedConfig["settings"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "dev", settings["label"])
	assert.Equal(t, "DEV", stackVars(t, res)["label"])
}

// TestImportContextValueWithCustomDelimiters verifies that resolving and deferring context values
// follow the configured template delimiters.
func TestImportContextValueWithCustomDelimiters(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Delimiters = []string{"[[", "]]"}
	template := `vars:
  label: '[[ .payload ]]'
  later: '[[ .deferred ]]'
`
	context := "      payload: \"[[ .name ]]\"\n      name: blue\n      deferred: \"it's [[ .vars.root_domain ]]\"\n"
	res := loadImportedStack(t, atmosConfig, context, template)
	vars := stackVars(t, res)
	assert.Equal(t, "blue", vars["label"])
	assert.Equal(t, "it's [[ .vars.root_domain ]]", vars["later"])
}

// TestImportContextContainerWithTemplateIsDeferred verifies that template strings nested in a map or
// slice context value are deferred or rendered like scalar values.
func TestImportContextContainerWithTemplateIsDeferred(t *testing.T) {
	template := `vars: '{{ .payload }}'
`
	importContext := "      name: blue\n      payload:\n        domain: '{{ .vars.root_domain }}'\n" +
		"        names:\n          - '{{ .name }}'\n        count: 2\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	vars := stackVars(t, res)
	assert.Equal(t, "{{ .vars.root_domain }}", vars["domain"])
	assert.Equal(t, []any{"blue"}, vars["names"])
	assert.Equal(t, 2, vars["count"])
}

// TestImportContextValueWithIndexTemplateIsDeferred verifies that the index builtin defers like field access.
func TestImportContextValueWithIndexTemplateIsDeferred(t *testing.T) {
	template := `vars:
  domain: '{{ .payload }}'
`
	importContext := "      payload: '{{ index . \"vars\" \"root_domain\" }}'\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	assert.Equal(t, `{{ index . "vars" "root_domain" }}`, stackVars(t, res)["domain"])
}

// TestImportContextStarlarkSourceIsNotRendered verifies that a !starlark body inside a container context
// value is left to the YAML-aware manifest pass, which does not execute template syntax in it.
func TestImportContextStarlarkSourceIsNotRendered(t *testing.T) {
	template := `vars: '{{ .payload }}'
`
	importContext := "      name: blue\n      payload:\n        script: !starlark 'return \"{{ .name }}\"'\n" +
		"        items:\n          - !starlark 'return \"{{ .name }}\"'\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	vars := stackVars(t, res)

	script, ok := vars["script"].(string)
	require.True(t, ok)
	assert.Equal(t, `return "{{ .name }}"`, starlarksource.Decode(script).Code)

	items, ok := vars["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	item, ok := items[0].(string)
	require.True(t, ok)
	assert.Equal(t, `return "{{ .name }}"`, starlarksource.Decode(item).Code)
}

// TestContextTemplateUnresolvedIgnoresActionText verifies that error classification inspects
// the template diagnostic rather than the displayed action text.
func TestContextTemplateUnresolvedIgnoresActionText(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true

	_, outOfRangeErr := processTmpl(atmosConfig, &tmplInput{
		name:          "import-context-value",
		value:         `{{ index (list "map has no entry for key") 5 }}`,
		data:          map[string]any{},
		ignoreMissing: false,
	})
	require.Error(t, outOfRangeErr)
	assert.False(t, contextTemplateUnresolved(outOfRangeErr))

	_, missingKeyErr := processTmpl(atmosConfig, &tmplInput{
		name:          "import-context-value",
		value:         `{{ .vars.root_domain }}`,
		data:          map[string]any{},
		ignoreMissing: false,
	})
	require.Error(t, missingKeyErr)
	assert.True(t, contextTemplateUnresolved(missingKeyErr))
}

// TestDeferredTemplatePlaceholderPreservesLiterals verifies that literal strings are preserved
// on both restoration paths and placeholders are scoped to the operation that created them.
func TestDeferredTemplatePlaceholderPreservesLiterals(t *testing.T) {
	literal := "*ATMOSDEFERTMPL7F3A9C"
	template := `vars:
  literal: "` + literal + `"
  domain: '{{ .payload }}'
`
	importContext := "      payload: '{{ .vars.root_domain }}'\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	vars := stackVars(t, res)
	assert.Equal(t, literal, vars["literal"])
	assert.Equal(t, "{{ .vars.root_domain }}", vars["domain"])

	// When nothing is deferred, both restoration paths return literal strings unchanged.
	delims, err := delimiters.Parse(nil)
	require.NoError(t, err)
	section := map[string]any{"literal": literal}
	processed, resolver, err := processStructuredTemplateRefs(&schema.AtmosConfiguration{}, section, map[string]any{}, delims, "stacks/deploy.yaml")
	require.NoError(t, err)
	assert.Empty(t, resolver.placeholder)
	assert.Equal(t, literal, restoreDeferredTemplateString(literal, delims, resolver.placeholder))
	assert.Equal(t, map[string]any{"literal": literal}, restoreDeferredTemplateValue(processed, delims, resolver.placeholder))
}

// TestImportContextCompoundStringResolvesImportOnlyRefsBeforeDeferring verifies that when a
// context value mixes an import-only reference with an unresolved component-scope reference,
// the import-only reference is resolved before deferral so only the unresolved reference remains.
func TestImportContextCompoundStringResolvesImportOnlyRefsBeforeDeferring(t *testing.T) {
	template := `vars:
  fqdn: '{{ .payload }}'
`
	importContext := "      prefix: blue\n      payload: '{{ .prefix }}-{{ .vars.domain }}'\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	assert.Equal(t, "blue-{{ .vars.domain }}", stackVars(t, res)["fqdn"])

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Delimiters = []string{"[[", "]]"}
	customTemplate := `vars:
  fqdn: '[[ .payload ]]'
`
	customContext := "      prefix: blue\n      payload: '[[ .prefix ]]-[[ .vars.domain ]]'\n"
	customRes := loadImportedStack(t, atmosConfig, customContext, customTemplate)
	assert.Equal(t, "blue-[[ .vars.domain ]]", stackVars(t, customRes)["fqdn"])

	// Go character literals (including quotes and escaped single quotes) inside an action
	// must not confuse the action scanner and prevent subsequent import-only refs from resolving.
	charLitContext := "      prefix: blue\n      payload: '{{ .vars.domain }}-{{ printf \"%c%c\" ''\"'' ''\\'''' }}-{{ .prefix }}'\n"
	charLitRes := loadImportedStack(t, &schema.AtmosConfiguration{}, charLitContext, template)
	assert.Equal(t, "{{ .vars.domain }}-\"'-blue", stackVars(t, charLitRes)["fqdn"])

	// A closing delimiter that starts with a quote character must be matched before quote scanning.
	quoteDelimConfig := &schema.AtmosConfiguration{}
	quoteDelimConfig.Templates.Settings.Enabled = true
	quoteDelimConfig.Templates.Settings.Delimiters = []string{"[[", "'>"}
	quoteDelimTemplate := "vars:\n  fqdn: \"[[ .payload '>\"\n"
	quoteDelimContext := "      prefix: blue\n      payload: \"[[ .prefix '>-[[ .vars.domain '>\"\n"
	quoteDelimRes := loadImportedStack(t, quoteDelimConfig, quoteDelimContext, quoteDelimTemplate)
	assert.Equal(t, "blue-[[ .vars.domain '>", stackVars(t, quoteDelimRes)["fqdn"])

	// Go template comments containing apostrophes or quotes must not confuse the action scanner.
	commentContext := "      prefix: blue\n      payload: '{{ .vars.domain }}-{{/* don''t break */}}-{{ .prefix }}'\n"
	commentRes := loadImportedStack(t, &schema.AtmosConfiguration{}, commentContext, template)
	assert.Equal(t, "{{ .vars.domain }}--blue", stackVars(t, commentRes)["fqdn"])

	// Trimmed actions whose trim marker has no adjacent whitespace should still resolve import-only refs,
	// and adjacent whitespace in the original text is trimmed.
	trimNoSpaceContext := "      prefix: blue\n      payload: '{{ .vars.domain }}-{{- .prefix }}'\n"
	trimNoSpaceRes := loadImportedStack(t, &schema.AtmosConfiguration{}, trimNoSpaceContext, template)
	assert.Equal(t, "{{ .vars.domain }}-blue", stackVars(t, trimNoSpaceRes)["fqdn"])

	trimWithSpaceContext := "      prefix: blue\n      payload: '{{ .vars.domain }} {{- .prefix }}'\n"
	trimWithSpaceRes := loadImportedStack(t, &schema.AtmosConfiguration{}, trimWithSpaceContext, template)
	assert.Equal(t, "{{ .vars.domain }}blue", stackVars(t, trimWithSpaceRes)["fqdn"])

	trimRightContext := "      prefix: blue\n      payload: '{{ .prefix -}}-{{ .vars.domain }}'\n"
	trimRightRes := loadImportedStack(t, &schema.AtmosConfiguration{}, trimRightContext, template)
	assert.Equal(t, "blue-{{ .vars.domain }}", stackVars(t, trimRightRes)["fqdn"])

	// Go template trimming only strips ASCII space/tab/CR/LF, not Unicode NBSP (\u00a0).
	trimLeftNBSPContext := "      prefix: blue\n      payload: \"{{ .vars.domain }}\\u00a0{{- .prefix }}\"\n"
	trimLeftNBSPRes := loadImportedStack(t, &schema.AtmosConfiguration{}, trimLeftNBSPContext, template)
	assert.Equal(t, "{{ .vars.domain }}\u00a0blue", stackVars(t, trimLeftNBSPRes)["fqdn"])

	trimRightNBSPContext := "      prefix: blue\n      payload: \"{{ .prefix -}}\\u00a0{{ .vars.domain }}\"\n"
	trimRightNBSPRes := loadImportedStack(t, &schema.AtmosConfiguration{}, trimRightNBSPContext, template)
	assert.Equal(t, "blue\u00a0{{ .vars.domain }}", stackVars(t, trimRightNBSPRes)["fqdn"])

	// Trim markers on deferred actions are applied to the literal text and removed, so a later pass
	// cannot consume whitespace produced by an adjacent rendered action.
	for _, tc := range []struct{ context, expected string }{
		{"      prefix: \"blue \"\n      payload: '{{ .prefix -}}{{- .vars.domain }}'\n", "blue {{.vars.domain }}"},
		{"      prefix: \"blue \"\n      payload: '{{ .prefix }} {{- .vars.domain }}'\n", "blue {{.vars.domain }}"},
		{"      suffix: \" green\"\n      payload: '{{ .vars.domain -}}{{ .suffix }}'\n", "{{ .vars.domain}} green"},
		{"      suffix: \" green\"\n      payload: '{{ .vars.domain -}} {{ .suffix }}'\n", "{{ .vars.domain}} green"},
		{"      prefix: blue\n      payload: '{{ .prefix }} {{- /* note */ -}} {{ .vars.domain }}'\n", "blue{{ .vars.domain }}"},
	} {
		tcRes := loadImportedStack(t, &schema.AtmosConfiguration{}, tc.context, template)
		assert.Equal(t, tc.expected, stackVars(t, tcRes)["fqdn"], tc.context)
	}
}

// TestImportContextPartialRenderingPropagatesPolicyDenial verifies that a policy denial during
// partial context rendering is returned immediately instead of being deferred as raw template text.
func TestImportContextPartialRenderingPropagatesPolicyDenial(t *testing.T) {
	templatePolicy(t, "function", "input.name == 'upper'", nil)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	template := `vars:
  secret: '{{ .payload }}'
`
	importContext := "      payload: '{{ .vars.domain }}-{{ upper \"token\" }}'\n"
	_, err := loadImportedStackErr(t, atmosConfig, importContext, template)
	require.Error(t, err)
	assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
}

// TestImportContextCredentialTemplateIsNotRendered verifies that a context value used in auth identity
// env stays a template for authentication, while the same value is rendered in ordinary sections.
func TestImportContextCredentialTemplateIsNotRendered(t *testing.T) {
	const payload = `{{ printf "%s" "blue" }}`
	importContext := "      payload: '" + payload + "'\n      tokens:\n        TOKEN: '" + payload + "'\n"
	template := `auth:
  identities:
    scalar:
      kind: aws/assume-role
      spec:
        env:
          TOKEN: '{{ .payload }}'
    container:
      kind: aws/assume-role
      spec:
        env: '{{ .tokens }}'
vars:
  label: '{{ .payload }}'
  auth:
    identities:
      data:
        spec:
          env:
            TOKEN: '{{ .payload }}'
`
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	token := func(section map[string]any, identity string) any {
		for _, key := range []string{"auth", "identities", identity, "spec", "env"} {
			next, ok := section[key].(map[string]any)
			require.True(t, ok, key)
			section = next
		}
		return section["TOKEN"]
	}
	assert.Equal(t, payload, token(res.DeepMergedConfig, "scalar"))
	assert.Equal(t, payload, token(res.DeepMergedConfig, "container"))
	vars := stackVars(t, res)
	assert.Equal(t, "blue", vars["label"])
	assert.Equal(t, "blue", token(vars, "data"), "auth-shaped vars are ordinary data")
}

// TestImportContextAuthShapedSettingsAreRendered verifies that auth-shaped settings are ordinary data
// when settings are rendered on their own, so a later vars template sees the value.
func TestImportContextAuthShapedSettingsAreRendered(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	template := `locals:
  stage: dev
settings:
  auth:
    identities:
      data:
        spec:
          env:
            TOKEN: '{{ .payload }}'
vars:
  label: '{{ .settings.auth.identities.data.spec.env.TOKEN | upper }}'
`
	res := loadImportedStack(t, atmosConfig, "      payload: '{{ .locals.stage }}'\n", template)
	assert.Equal(t, "DEV", stackVars(t, res)["label"])
}

// TestImportContextDatasourceIsSharedWithManifest verifies that a datasource defined by a context
// value stays available to the later actions of the manifest that uses the value.
func TestImportContextDatasourceIsSharedWithManifest(t *testing.T) {
	t.Setenv("IMPORT_CONTEXT_DATASOURCE", `{"name":"blue"}`)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  definition: '{{ .definition }}'
  label: '{{ (datasource "cfg").name }}'
`
	importContext := `      definition: '{{ defineDatasource "cfg" "env:///IMPORT_CONTEXT_DATASOURCE?type=application/json" }}'
`
	res := loadImportedStack(t, atmosConfig, importContext, template)
	assert.Equal(t, "blue", stackVars(t, res)["label"])
}

// TestSectionTemplatesUseManifestPathForPolicy verifies that settings are rendered with the
// manifest's real path as their policy source. A path relative to the stacks directory does not
// resolve from the working directory, so a rule on the source would deny the manifest's own calls.
func TestSectionTemplatesUseManifestPathForPolicy(t *testing.T) {
	templatePolicy(t, "function", "input.name == 'env' && input.provenance != 'local'", nil)
	t.Setenv("SECTION_POLICY_LABEL", "blue")

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	template := `locals:
  stage: dev
settings:
  label: '{{ env "SECTION_POLICY_LABEL" }}'
vars:
  label: '{{ .settings.label | upper }}'
`
	res := loadImportedStack(t, atmosConfig, "      name: unused\n", template)
	assert.Equal(t, "BLUE", stackVars(t, res)["label"])
}

// TestImportContextPartialRenderingPreservesVariableBindings verifies that a template string
// declaring a Go template variable is preserved intact during partial context rendering so
// dependent variable references keep their binding in the later component pass.
func TestImportContextPartialRenderingPreservesVariableBindings(t *testing.T) {
	template := `vars:
  fqdn: '{{ .payload }}'
`
	for _, name := range []string{"$p", "$café", "$δ1"} {
		t.Run(name, func(t *testing.T) {
			value := `{{ ` + name + ` := "blue" }}{{ ` + name + ` }}-{{ .vars.domain }}`
			importContext := "      payload: '" + value + "'\n"
			res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
			assert.Equal(t, value, stackVars(t, res)["fqdn"])
		})
	}
}

// TestImportContextDatasourceNameInTextIsDeferred verifies that a context value which only mentions
// defineDatasource, without calling it, is still resolved and deferred like any other value.
func TestImportContextDatasourceNameInTextIsDeferred(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	template := `vars:
  fqdn: '{{ .payload }}'
`
	for name, tc := range map[string]struct{ payload, expected string }{
		"literal": {`{{ .prefix }}-defineDatasource-{{ .vars.domain }}`, `blue-defineDatasource-{{ .vars.domain }}`},
		"comment": {`{{ .prefix }}{{/* defineDatasource */}}-{{ .vars.domain }}`, `blue-{{ .vars.domain }}`},
		"string":  {`{{ printf "%s-defineDatasource" .prefix }}-{{ .vars.domain }}`, `blue-defineDatasource-{{ .vars.domain }}`},
	} {
		t.Run(name, func(t *testing.T) {
			res := loadImportedStack(t, atmosConfig, "      prefix: blue\n      payload: '"+tc.payload+"'\n", template)
			assert.Equal(t, tc.expected, stackVars(t, res)["fqdn"])
		})
	}
}

// TestImportContextDatasourceCheckSeesManifestDefinition verifies that a context value which checks
// for a datasource is evaluated with the datasources the manifest has defined before it.
func TestImportContextDatasourceCheckSeesManifestDefinition(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  a_definition: '{{ defineDatasource "cfg" "env:///IMPORT_CONTEXT_DATASOURCE?type=application/json" }}'
  exists: '{{ .check }}'
`
	importContext := `      alias: cfg
      check: '{{ datasourceExists .alias }}'
`
	res := loadImportedStack(t, atmosConfig, importContext, template)
	assert.Equal(t, "true", stackVars(t, res)["exists"])
}

// TestImportContextDatasourceCheckWithMissingFieldFails verifies that a datasource check or read which
// also needs a field the manifest does not have reports that field instead of a wrong answer.
func TestImportContextDatasourceCheckWithMissingFieldFails(t *testing.T) {
	t.Setenv("IMPORT_CONTEXT_DATASOURCE", `{"name":"blue"}`)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  a_definition: '{{ defineDatasource "cfg" "env:///IMPORT_CONTEXT_DATASOURCE?type=application/json" }}'
  exists: '{{ .check }}'
`
	for name, check := range map[string]string{
		"separate actions": `{{ datasourceExists .alias }}-{{ .vars.domain }}`,
		"control":          `{{ if datasourceExists .alias }}{{ .vars.domain }}{{ end }}`,
		"reader":           `{{ (datasource .alias).name }}-{{ .vars.domain }}`,
	} {
		t.Run(name, func(t *testing.T) {
			importContext := "      alias: cfg\n      check: '" + check + "'\n"
			_, err := loadImportedStackErr(t, atmosConfig, importContext, template)
			require.ErrorContains(t, err, `map has no entry for key "vars"`)
		})
	}
}

// TestImportContextActionsRunOnce verifies that resolving a context value which has to be deferred
// does not run the actions around the unresolved reference more than once.
func TestImportContextActionsRunOnce(t *testing.T) {
	delims, err := delimiters.Parse(nil)
	require.NoError(t, err)

	for name, tc := range map[string]struct{ payload, expected string }{
		"field":   {`{{ call .run }}-{{ .vars.domain }}`, `ran-{{ .vars.domain }}`},
		"index":   {`{{ call .run }}-{{ index . "vars" "domain" }}`, `ran-{{ index . "vars" "domain" }}`},
		"control": {`{{ call .run }}-{{ if .vars.domain }}x{{ end }}`, `{{ call .run }}-{{ if .vars.domain }}x{{ end }}`},
	} {
		t.Run(name, func(t *testing.T) {
			runs := 0
			context := map[string]any{"payload": tc.payload, "run": func() string {
				runs++
				return "ran"
			}}
			atmosConfig := &schema.AtmosConfiguration{}
			atmosConfig.Templates.Settings.Enabled = true
			value, resolver, err := processStructuredTemplateRefs(atmosConfig, "{{ .payload }}", context, delims, "")
			require.NoError(t, err)
			assert.Equal(t, tc.expected, restoreDeferredTemplateValue(value, delims, resolver.placeholder))
			assert.Equal(t, 1, runs)
		})
	}
}

// TestImportContextIndexOfMissingKeyIsDeferredSeparately verifies that an index lookup that fails on an
// existing field is deferred without also deferring the import-only references next to it.
func TestImportContextIndexOfMissingKeyIsDeferredSeparately(t *testing.T) {
	template := `vars:
  fqdn: '{{ .payload }}'
`
	importContext := "      prefix: blue\n      vars: {}\n" +
		"      payload: '{{ .prefix }}-{{ index .vars \"domain\" \"suffix\" }}'\n"
	res := loadImportedStack(t, &schema.AtmosConfiguration{}, importContext, template)
	assert.Equal(t, `blue-{{ index .vars "domain" "suffix" }}`, stackVars(t, res)["fqdn"])
}

// TestImportContextFailureIsReportedByManifest verifies that an action that fails for a reason other
// than a missing field is reported while loading, even when another action has to be deferred.
func TestImportContextFailureIsReportedByManifest(t *testing.T) {
	template := `vars:
  fqdn: '{{ .payload }}'
`
	for _, payload := range []string{
		`{{ index "x" 99 }}-{{ .vars.domain }}`,
		`{{ .prefix }}-{{ index "x" 99 }}-{{ .vars.domain }}`,
		`{{ .vars.domain }}-{{ index "x" 99 }}`,
	} {
		_, err := loadImportedStackErr(t, &schema.AtmosConfiguration{}, "      prefix: blue\n      payload: '"+payload+"'\n", template)
		require.ErrorContains(t, err, "index out of range: 99", payload)
	}
}

// TestImportContextNamedTemplateDatasourceIsSharedWithManifest verifies that a datasource defined
// inside a named template of a context value stays available to the manifest.
func TestImportContextNamedTemplateDatasourceIsSharedWithManifest(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  definition: '{{ .definition }}'
  exists: '{{ datasourceExists "cfg" }}'
`
	importContext := `      definition: '{{ define "setup" }}{{ defineDatasource "cfg" "env:///CONFIG" }}{{ end }}{{ template "setup" . }}'
`
	res := loadImportedStack(t, atmosConfig, importContext, template)
	assert.Equal(t, "true", stackVars(t, res)["exists"])
}

// TestImportContextResolvableValueStaysInManifest verifies that a context value whose fields are all
// known is not run ahead of the manifest: it is rendered in place, after the actions that precede it.
func TestImportContextResolvableValueStaysInManifest(t *testing.T) {
	delims, err := delimiters.Parse(nil)
	require.NoError(t, err)

	runs := 0
	payload := `{{ call .run }}-{{ .prefix }}`
	context := map[string]any{"payload": payload, "prefix": "blue", "run": func() string {
		runs++
		return "ran"
	}}
	value, resolver, err := processStructuredTemplateRefs(&schema.AtmosConfiguration{}, "{{ .payload }}", context, delims, "")
	require.NoError(t, err)
	assert.NotContains(t, value, "ran")
	assert.Equal(t, []string{payload}, resolver.inPlace.values)
	assert.Empty(t, resolver.placeholder)
	assert.Zero(t, runs)
}

// TestImportContextPolicyDenialPrecedesLaterAction verifies that a denied action of the manifest stops
// the load before a context value used after it can write a file.
func TestImportContextPolicyDenialPrecedesLaterAction(t *testing.T) {
	templatePolicy(t, "function", "input.name == 'env'", nil)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  a_denied: '{{ env "TOKEN" }}'
  b_write: '{{ .payload }}'
`
	// file.Write only writes below the working directory.
	t.Chdir(t.TempDir())
	importContext := "      out: out.txt\n      payload: '{{ file.Write .out \"x\" }}'\n"
	_, err := loadImportedStackErr(t, atmosConfig, importContext, template)
	require.Error(t, err)
	assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
	assert.NoFileExists(t, "out.txt")
}

// TestImportContextLiveCallFollowsManifestBranch verifies that a context value that changes something
// outside the stack configuration does not run when the manifest skips the branch that uses it.
func TestImportContextLiveCallFollowsManifestBranch(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  a: '{{ if .enabled }}'
  b: '{{ .payload }}'
  c: '{{ end }}'
`
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			// file.Write only writes below the working directory.
			t.Chdir(t.TempDir())
			importContext := fmt.Sprintf("      enabled: %t\n      names: [out.txt]\n", enabled) +
				"      payload: '{{ file.Write (index .names 0) \"x\" }}'\n"
			loadImportedStack(t, atmosConfig, importContext, template)
			if enabled {
				assert.FileExists(t, "out.txt")
			} else {
				assert.NoFileExists(t, "out.txt")
			}
		})
	}
}

// TestImportContextDatasourceReaderUsesManifestAlias verifies that a context value reads the datasource
// the manifest defined for its alias, even when the alias is itself a valid datasource URL.
func TestImportContextDatasourceReaderUsesManifestAlias(t *testing.T) {
	t.Setenv("IMPORT_CONTEXT_ALIAS", `{"name":"alias"}`)
	t.Setenv("IMPORT_CONTEXT_TARGET", `{"name":"target"}`)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	template := `vars:
  a_definition: '{{ defineDatasource "env:///IMPORT_CONTEXT_ALIAS?type=application/json" "env:///IMPORT_CONTEXT_TARGET?type=application/json" }}'
  name: '{{ .payload }}'
`
	importContext := `      aliases: ["env:///IMPORT_CONTEXT_ALIAS?type=application/json"]
      payload: '{{ (datasource (index .aliases 0)).name }}'
`
	res := loadImportedStack(t, atmosConfig, importContext, template)
	assert.Equal(t, "target", stackVars(t, res)["name"])
}

// TestImportContextDeferredCallKeepsSourcePolicy verifies that a policy rule scoped to the child
// manifest applies to a context value whose fields only a component provides. The component pass has no
// single source file, so the rule would not match there.
func TestImportContextDeferredCallKeepsSourcePolicy(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	template := `vars:
  value: '{{ .payload }}'
`
	load := func(t *testing.T, payload string) (*schema.StackManifestProcessingResult, error) {
		t.Helper()
		return loadImportedStackErr(t, atmosConfig, "      payload: '"+payload+"'\n", template)
	}

	t.Run("live call is not deferred", func(t *testing.T) {
		templatePolicy(t, "function", "input.name == 'env' && input.source_file.endsWith('tmpl.yaml.tmpl')", nil)
		_, err := load(t, `{{ env .vars.secret_name }}`)
		require.ErrorContains(t, err, `map has no entry for key "vars"`)
	})
	for name, payload := range map[string]string{
		"action":  `{{ upper .vars.name }}`,
		"control": `{{ if .vars.name }}{{ upper .vars.name }}{{ end }}`,
	} {
		t.Run("denied "+name, func(t *testing.T) {
			templatePolicy(t, "function", "input.name == 'upper' && input.source_file.endsWith('tmpl.yaml.tmpl')", nil)
			_, err := load(t, payload)
			require.Error(t, err)
			assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
		})
	}
	t.Run("allowed call and builtin are deferred", func(t *testing.T) {
		templatePolicy(t, "function", "input.name != 'upper'", nil)
		payload := `{{ index .vars "name" | upper }}`
		res, err := load(t, payload)
		require.NoError(t, err)
		assert.Equal(t, payload, stackVars(t, res)["value"])
	})
}

// customDelimitersConfig returns a configuration whose templates use "[[" and "]]", which the pass over
// the whole manifest does not execute.
func customDelimitersConfig() *schema.AtmosConfiguration {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Templates.Settings.Enabled = true
	atmosConfig.Templates.Settings.Sprig.Enabled = true
	atmosConfig.Templates.Settings.Gomplate.Enabled = true
	atmosConfig.Templates.Settings.Delimiters = []string{"[[", "]]"}
	return atmosConfig
}

// TestImportContextLiveCallWithCustomDelimiters verifies that a live call is resolved with the import
// context, or deferred when only a component can run it, instead of being left for a manifest pass that
// does not know the delimiters.
func TestImportContextLiveCallWithCustomDelimiters(t *testing.T) {
	t.Setenv("IMPORT_CONTEXT_PROBE", "blue")

	for name, tc := range map[string]struct{ locals, payload, want string }{
		"resolved":             {payload: `[[ env .name ]]`, want: "blue"},
		"resolved with locals": {locals: "locals:\n  stage: dev\n", payload: `[[ env .name ]]`, want: "blue"},
		"component field":      {payload: `[[ env .vars.name ]]`, want: `[[ env .vars.name ]]`},
		"component function":   {payload: `[[ (atmos.Component "vpc" "dev").vars.id ]]`, want: `[[ (atmos.Component "vpc" "dev").vars.id ]]`},
		"datasource check":     {payload: `[[ datasourceExists "cfg" ]]`, want: `[[ datasourceExists "cfg" ]]`},
	} {
		t.Run(name, func(t *testing.T) {
			importContext := "      name: IMPORT_CONTEXT_PROBE\n      payload: '" + tc.payload + "'\n"
			res := loadImportedStack(t, customDelimitersConfig(), importContext, tc.locals+"vars:\n  value: '[[ .payload ]]'\n")
			assert.Equal(t, tc.want, stackVars(t, res)["value"])
		})
	}
}

// TestImportContextPolicyWithCustomDelimiters verifies that rules scoped to the child manifest apply to
// its context values before they are deferred to a render that has no source file.
func TestImportContextPolicyWithCustomDelimiters(t *testing.T) {
	for name, tc := range map[string]struct {
		kind, rule, locals, payload string
		denied                      bool
	}{
		"resolved call":       {"function", "input.name == 'env'", "", `[[ env "TOKEN" ]]`, true},
		"with locals":         {"function", "input.name == 'env'", "locals:\n  stage: dev\n", `[[ env "TOKEN" ]]`, true},
		"deferred call":       {"function", "input.name == 'env'", "", `[[ env .vars.name ]]`, true},
		"deferred method":     {"function", "input.name == 'file.Read'", "", `[[ file.Read .vars.path ]]`, true},
		"namespace variable":  {"function", "input.name == 'file.Read'", "", `[[ $f := file ]][[ $f.Read .vars.path ]]`, true},
		"datasource registry": {"function", "input.name == 'datasourceExists'", "", `[[ datasourceExists "cfg" ]]`, true},
		"deferred address":    {"source", "input.scheme == 'file'", "", `[[ (datasource .vars.alias).name ]]`, true},
		"other method":        {"function", "input.name == 'file.Read'", "", `[[ file.Exists .vars.path ]]`, false},
	} {
		t.Run(name, func(t *testing.T) {
			templatePolicy(t, tc.kind, tc.rule+" && input.source_file.endsWith('tmpl.yaml.tmpl')", nil)
			res, err := loadImportedStackErr(t, customDelimitersConfig(), "      payload: '"+tc.payload+"'\n", tc.locals+"vars:\n  value: '[[ .payload ]]'\n")
			if tc.denied {
				require.Error(t, err)
				assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.payload, stackVars(t, res)["value"])
		})
	}
}

// TestImportContextEnvNamespaceKeepsSourcePolicy verifies that a rule for a method of the Gomplate env
// namespace applies to a deferred value that holds the namespace in a variable. Only the component pass
// without Sprig has that namespace: "env" is always Sprig's function when the manifest loads.
func TestImportContextEnvNamespaceKeepsSourcePolicy(t *testing.T) {
	atmosConfig := customDelimitersConfig()
	atmosConfig.Templates.Settings.Sprig.Enabled = false
	const manifest = "vars:\n  value: '[[ .payload ]]'\n"
	const deferred = `[[ $e := env ]][[ $e.Getenv .vars.name ]]`

	for function, denied := range map[string]bool{"env.Getenv": true, "env.ExpandEnv": true, "file.Read": false} {
		t.Run(function, func(t *testing.T) {
			templatePolicy(t, "function", "input.name == '"+function+"' && input.source_file.endsWith('tmpl.yaml.tmpl')", nil)
			res, err := loadImportedStackErr(t, atmosConfig, "      payload: '"+deferred+"'\n", manifest)
			if denied {
				require.Error(t, err)
				assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
				assert.ErrorContains(t, err, strconv.Quote(function), "the error names the refused function")
				assert.ErrorContains(t, err, "[[ .payload ]]", "the error shows the reference to the refused value")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, deferred, stackVars(t, res)["value"])
		})
	}

	t.Run("Sprig function", func(t *testing.T) {
		// With Sprig, env is a function that reads one variable, so rules for the namespace methods do not apply.
		templatePolicy(t, "function", "input.name == 'env.Getenv'", nil)
		const payload = `[[ env .vars.name ]]`
		res := loadImportedStack(t, customDelimitersConfig(), "      payload: '"+payload+"'\n", manifest)
		assert.Equal(t, payload, stackVars(t, res)["value"])
	})
}

// TestImportContextPolicyErrorHidesRenderedValue verifies that the error for a refused function names the
// reference in the manifest and not the value, which can contain the output of actions that already ran.
func TestImportContextPolicyErrorHidesRenderedValue(t *testing.T) {
	const secret = "resolved-secret"
	const refused = `[[ file.Read .vars.path ]]`
	const mixed = `[[ env "IMPORT_CONTEXT_PROBE" ]]-`

	for name, tc := range map[string]struct {
		files     map[string]string
		reference string
	}{
		"rendered with the value": {
			files: map[string]string{
				"dev.yaml":       "import:\n  - path: tmpl.yaml.tmpl\n    context:\n      payload: '" + mixed + refused + "'\n",
				"tmpl.yaml.tmpl": "vars:\n  value: '[[ .payload ]]'\n",
			},
			reference: "[[ .payload ]]",
		},
		"rendered earlier in settings": {
			files: map[string]string{
				"dev.yaml":       "import:\n  - path: tmpl.yaml.tmpl\n    context:\n      payload: '" + refused + "'\n",
				"tmpl.yaml.tmpl": "locals:\n  stage: dev\nsettings:\n  label: '" + mixed + "[[ .payload ]]'\nvars:\n  value: '[[ .settings.label ]]'\n",
			},
			reference: "[[ .settings.label ]]",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("IMPORT_CONTEXT_PROBE", secret)
			templatePolicy(t, "function", "input.name == 'file.Read'", nil)
			dir := writeStackFixture(t, tc.files)
			_, err := ProcessYAMLConfigFile(
				customDelimitersConfig(), dir, filepath.Join(dir, "dev.yaml"), map[string]map[string]any{}, nil,
				false, false, false, false, nil, nil, nil, nil, "",
			)
			require.Error(t, err)
			assert.True(t, guard.IsPolicyError(err), "expected policy error, got: %v", err)
			assert.ErrorContains(t, err, strconv.Quote("file.Read"))
			assert.ErrorContains(t, err, strconv.Quote(tc.reference))
			assert.NotContains(t, err.Error(), secret)
		})
	}
}

// TestImportContextSyntaxErrorRunsNothing verifies that no action of a context value runs when a later
// part of the value has a syntax error.
func TestImportContextSyntaxErrorRunsNothing(t *testing.T) {
	t.Run("default delimiters", func(t *testing.T) {
		// file.Write only writes below the working directory.
		t.Chdir(t.TempDir())
		atmosConfig := customDelimitersConfig()
		atmosConfig.Templates.Settings.Delimiters = nil
		_, err := loadImportedStackErr(t, atmosConfig, "      payload: '{{ file.Write \"out.txt\" \"x\" }}{{ ) }}'\n", "vars:\n  value: '{{ .payload }}'\n")
		require.ErrorContains(t, err, "unexpected right paren")
		assert.NoFileExists(t, "out.txt")
	})
	t.Run("custom delimiters", func(t *testing.T) {
		t.Chdir(t.TempDir())
		payload := `[[ file.Write "out.txt" "x" ]][[ ) ]]`
		res := loadImportedStack(t, customDelimitersConfig(), "      payload: '"+payload+"'\n", "vars:\n  value: '[[ .payload ]]'\n")
		assert.Equal(t, payload, stackVars(t, res)["value"])
		assert.NoFileExists(t, "out.txt")
	})
}

// TestImportContextDeferredQuoteDelimiter verifies that a custom left delimiter containing quotes
// is restored after YAML parsing in both the manifest and section paths, so quotes in the delimiter
// do not break the YAML scalar quoting.
func TestImportContextDeferredQuoteDelimiter(t *testing.T) {
	atmosConfig := customDelimitersConfig()
	atmosConfig.Templates.Settings.Delimiters = []string{`'"<`, `>"'`}
	deferred := `'"< .vars.later >"'`

	t.Run("manifest path", func(t *testing.T) {
		res := loadImportedStack(
			t,
			atmosConfig,
			"      live: ok\n      payload: "+strconv.Quote(deferred)+"\n",
			"vars:\n  live: "+strconv.Quote(`'"< .live >"'`)+"\n  value: "+strconv.Quote(`'"< .payload >"'`)+"\n",
		)
		vars := stackVars(t, res)
		assert.Equal(t, "ok", vars["live"])
		assert.Equal(t, deferred, vars["value"])
	})

	t.Run("section path", func(t *testing.T) {
		dir := writeStackFixture(t, map[string]string{
			"dev.yaml": "import:\n  - path: tmpl.yaml.tmpl\n    context:\n      live: ok\n      payload: " + strconv.Quote(deferred) + "\n",
			"tmpl.yaml.tmpl": "locals:\n  stage: dev\nsettings:\n  live: " + strconv.Quote(`'"< .live >"'`) +
				"\n  value: " + strconv.Quote(`'"< .payload >"'`) + "\nvars:\n  value: " + strconv.Quote(`'"< .settings.value >"'`) + "\n",
		})
		res, err := ProcessYAMLConfigFile(
			atmosConfig, dir, filepath.Join(dir, "dev.yaml"), map[string]map[string]any{}, nil,
			false, false, false, false, nil, nil, nil, nil, "",
		)
		require.NoError(t, err)
		assert.Equal(t, deferred, stackVars(t, res)["value"])
	})
}
