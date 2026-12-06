package stack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource/sourcetest"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Regression tests for #3833: the public stack APIs returned the internal YAML function source
// transport in their maps and custom YAML tags (which yamldecode rejects) in their documents.

func loadProjectConfig(t *testing.T, project sourcetest.Project) schema.AtmosConfiguration {
	t.Helper()
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project.Dir)
	t.Setenv("ATMOS_BASE_PATH", project.Dir)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{AtmosCliConfigPath: project.Dir, AtmosBasePath: project.Dir}, true)
	require.NoError(t, err)
	return atmosConfig
}

func appVars(t *testing.T, stackConfig map[string]any) map[string]any {
	t.Helper()
	components, ok := stackConfig["components"].(map[string]any)
	require.True(t, ok, "components section")
	terraform, ok := components["terraform"].(map[string]any)
	require.True(t, ok, "terraform section")
	app, ok := terraform["app"].(map[string]any)
	require.True(t, ok, "app component")
	vars, ok := app["vars"].(map[string]any)
	require.True(t, ok, "app vars")
	return vars
}

func TestProcessYAMLConfigFilesReturnsPlainFunctionStrings(t *testing.T) {
	project := sourcetest.WriteProject(t)
	atmosConfig := loadProjectConfig(t, project)

	list, stacks, rawConfigs, err := ProcessYAMLConfigFiles(&atmosConfig, project.StacksDir, project.ComponentsDir,
		"", "", "", []string{project.StackFile}, false, false, false)
	require.NoError(t, err)

	t.Run("maps", func(t *testing.T) {
		require.Len(t, stacks, 1)
		for _, stackConfig := range stacks {
			config, ok := stackConfig.(map[string]any)
			require.True(t, ok)
			sourcetest.RequireExpectedVars(t, appVars(t, config))
		}
		sourcetest.RequireNoTransport(t, stacks, project)
		sourcetest.RequireNoTransport(t, rawConfigs, project)
	})

	t.Run("documents decode without custom tags", func(t *testing.T) {
		require.Len(t, list, 1)
		sourcetest.RequireNoTransportText(t, list[0], project)
		assert.NotContains(t, list[0], `!env "AWS_REGION"`, "a custom tag would make yamldecode fail")
		var document map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(list[0]), &document))
		sourcetest.RequireExpectedVars(t, appVars(t, document))
		// Every remaining tag must be a core tag: a plain decoder would reject anything else.
		var node yaml.Node
		require.NoError(t, yaml.Unmarshal([]byte(list[0]), &node))
		assert.False(t, hasFunctionTag(&node))
	})
}

func TestProcessYAMLConfigFileReturnsPlainFunctionStrings(t *testing.T) {
	project := sourcetest.WriteProject(t)
	atmosConfig := loadProjectConfig(t, project)

	result, err := ProcessYAMLConfigFile(&atmosConfig, project.StacksDir, project.StackFile,
		map[string]map[string]any{}, nil, false, false, false, false, nil, nil, nil, nil, "")
	require.NoError(t, err)
	require.NotNil(t, result)

	sourcetest.RequireExpectedVars(t, appVars(t, result.DeepMergedConfig))
	sourcetest.RequireNoTransport(t, result, project)
}

func TestPlainYAMLDocuments(t *testing.T) {
	untagged := "vars:\n  stage: dev\n"
	tagged := "vars:\n  region: !env \"AWS_REGION\"\n  labels: !ci.labels [a, b]\n"

	got, err := plainStackDocuments([]string{untagged, tagged}, nil, nil, nil)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, untagged, got[0], "a document without custom tags is returned byte for byte")
	assert.Equal(t, "vars:\n  region: '!env AWS_REGION'\n  labels: '!ci.labels [a, b]'\n", got[1])

	got, err = plainStackDocuments(nil, nil, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	_, err = plainStackDocuments([]string{"vars: [unclosed"}, nil, nil, nil)
	require.Error(t, err, "a document that cannot be parsed is an error, not silently passed through")
}

func TestPlainStackConfigs(t *testing.T) {
	assert.Nil(t, plainStackConfigs(nil))
	configs := map[string]map[string]any{"dev": {"vars": map[string]any{"stage": "dev"}}}
	got := plainStackConfigs(configs)
	assert.Equal(t, configs, got)
	got["prod"] = map[string]any{}
	_, leaked := configs["prod"]
	assert.False(t, leaked, "the outer map is a new map")
}

func TestPublicStackAPIsReturnProcessingErrors(t *testing.T) {
	project := sourcetest.WriteProject(t)
	atmosConfig := loadProjectConfig(t, project)
	missing := filepath.Join(project.StacksDir, "missing.yaml")

	list, stacks, raw, err := ProcessYAMLConfigFiles(&atmosConfig, project.StacksDir, project.ComponentsDir,
		"", "", "", []string{missing}, false, false, false)
	require.Error(t, err)
	assert.Nil(t, list)
	assert.Nil(t, stacks)
	assert.Nil(t, raw)

	result, err := ProcessYAMLConfigFile(&atmosConfig, project.StacksDir, missing,
		map[string]map[string]any{}, nil, false, false, false, false, nil, nil, nil, nil, "")
	require.Error(t, err)
	assert.Nil(t, result)
}

// hasFunctionTag reports whether any node carries a local tag such as !env (not a core tag such as !!str).
func hasFunctionTag(node *yaml.Node) bool {
	if len(node.Tag) > 1 && node.Tag[0] == '!' && node.Tag[1] != '!' {
		return true
	}
	for _, child := range node.Content {
		if hasFunctionTag(child) {
			return true
		}
	}
	return false
}

func TestPlainYAMLDocumentsConvertEmbeddedSources(t *testing.T) {
	// A template that interpolates a function value into text leaves the source inside an
	// ordinary scalar; the document must read the same as the converted map.
	embedded := "prefix-" + (yamlsource.Source{Tag: "!env", Argument: "AWS_REGION", File: "/abs/stacks/dev.yaml"}).Encode() + "-suffix"
	document, err := yaml.Marshal(map[string]any{"vars": map[string]any{"name": embedded}})
	require.NoError(t, err)

	got, err := plainStackDocuments([]string{string(document)}, nil, nil, nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.NotContains(t, got[0], "atmos-yaml-source")
	var decoded map[string]map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(got[0]), &decoded))
	assert.Equal(t, "prefix-!env AWS_REGION-suffix", decoded["vars"]["name"])
	assert.Equal(t, yamlsource.PlainMap(map[string]any{"name": embedded})["name"], decoded["vars"]["name"],
		"the document and the map agree")
}

func TestPlainYAMLDocumentsWrapParseErrors(t *testing.T) {
	_, err := plainStackDocuments([]string{"vars: [unclosed"}, nil, nil, nil)
	require.ErrorIs(t, err, errUtils.ErrPublicYAMLConversion)
}

func TestProcessYAMLConfigFilesConvertsSourcesInterpolatedByImportTemplates(t *testing.T) {
	// An import context value tagged with !env is rendered into ordinary text by the imported
	// template, so the source ends up inside a plain scalar of the YAML document.
	project := sourcetest.WriteProject(t)
	catalog := filepath.Join(project.StacksDir, "catalog")
	require.NoError(t, os.MkdirAll(catalog, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(catalog, "app.yaml"),
		[]byte("components:\n  terraform:\n    app:\n      vars:\n        name: \"{{ .region }}-suffix\"\n"), 0o600))
	require.NoError(t, os.WriteFile(project.StackFile,
		[]byte("import:\n  - path: catalog/app\n    context:\n      region: !env AWS_REGION\nvars:\n  stage: dev\n"), 0o600))
	atmosConfig := loadProjectConfig(t, project)

	list, stacks, _, err := ProcessYAMLConfigFiles(&atmosConfig, project.StacksDir, project.ComponentsDir,
		"", "", "", []string{project.StackFile}, false, false, false)
	require.NoError(t, err)

	require.Len(t, list, 1)
	sourcetest.RequireNoTransportText(t, list[0], project)
	var document map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(list[0]), &document))
	assert.Equal(t, "!env AWS_REGION-suffix", appVars(t, document)["name"])

	require.Len(t, stacks, 1)
	for _, stackConfig := range stacks {
		config, ok := stackConfig.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "!env AWS_REGION-suffix", appVars(t, config)["name"], "the map and the document agree")
	}
}

func TestPlainYAMLDocumentsDropCollidingConvertedKeys(t *testing.T) {
	document := "vars:\n  ? !env KEY\n  : from_tag\n  '!env KEY': authored\n  ? !env OTHER\n  : kept\n"
	got, err := plainStackDocuments([]string{document}, nil, nil, nil)
	require.NoError(t, err)
	var decoded map[string]map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(got[0]), &decoded), "the public document must decode:\n%s", got[0])
	assert.Equal(t, map[string]any{"!env KEY": "authored", "!env OTHER": "kept"}, decoded["vars"],
		"an authored key keeps its entry, as in the public maps")
}

func TestPlainStackDocumentsAgreeWithMapsOnKeyCollisions(t *testing.T) {
	// Two manifests can define the same tagged key; their sources differ only by position, so
	// both keys survive the merge and convert to the same "!env KEY". The document must keep
	// the same entry as the map, whatever order the YAML encoder writes the keys in.
	for first := 1; first <= 30; first++ {
		for _, second := range []int{first + 1, first + 9, first * 10} {
			a := (yamlsource.Source{Tag: "!env", Argument: "KEY", File: "/stacks/a.yaml", Line: first}).Encode()
			b := (yamlsource.Source{Tag: "!env", Argument: "KEY", File: "/stacks/a.yaml", Line: second}).Encode()
			stack := map[string]any{"vars": map[string]any{a: "from a", b: "from b", "plain": "kept"}}
			stacks := map[string]any{"dev": stack}
			document, err := u.ConvertToYAML(stack)
			require.NoError(t, err)
			plainStacks := yamlsource.PlainMap(stacks)

			got, err := plainStackDocuments([]string{document}, []string{"dev"}, stacks, plainStacks)
			require.NoError(t, err)
			var decoded map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(got[0]), &decoded))
			require.Equal(t, plainStacks["dev"], decoded, "lines %d and %d", first, second)
		}
	}
}

func TestPlainStackDocumentsFallBackWithoutAMatchingStack(t *testing.T) {
	document := "vars:\n  region: !env \"AWS_REGION\"\n"
	got, err := plainStackDocuments([]string{document}, []string{"dev"}, map[string]any{"other": map[string]any{"a": 1}}, map[string]any{"other": map[string]any{"a": 1}})
	require.NoError(t, err)
	assert.Equal(t, "vars:\n  region: '!env AWS_REGION'\n", got[0])
}

func TestPlainStackDocumentsPairEachDocumentWithItsOwnStack(t *testing.T) {
	// Two stacks whose YAML is identical once tags are restored, but whose colliding keys come
	// from different positions: Plain may keep a different entry in each, and each document must
	// follow its own stack, not the other stack's rendering.
	newStack := func(first, second int) map[string]any {
		a := (yamlsource.Source{Tag: "!env", Argument: "KEY", File: "/stacks/x.yaml", Line: first}).Encode()
		b := (yamlsource.Source{Tag: "!env", Argument: "KEY", File: "/stacks/x.yaml", Line: second}).Encode()
		return map[string]any{"vars": map[string]any{a: "first line", b: "second line"}}
	}
	stacks := map[string]any{"one": newStack(1, 2), "two": newStack(2, 1)}
	var documents []string
	for _, name := range []string{"one", "two"} {
		document, err := u.ConvertToYAML(stacks[name])
		require.NoError(t, err)
		documents = append(documents, document)
	}
	plainStacks := yamlsource.PlainMap(stacks)

	got, err := plainStackDocuments(documents, []string{"one", "two"}, stacks, plainStacks)
	require.NoError(t, err)
	for i, name := range []string{"one", "two"} {
		var decoded map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(got[i]), &decoded))
		assert.Equal(t, plainStacks[name], decoded, "document %d follows stack %q", i, name)
	}
	assert.NotEqual(t, plainStacks["one"], plainStacks["two"], "the two stacks keep different entries")
}

func TestPlainStackDocumentsIgnoreAStackWhoseYAMLDiffers(t *testing.T) {
	// a.yaml and a.yml share the name "a"; the map holds only one of them, so the other
	// document must not be rendered from it.
	document := "vars:\n  region: !env \"AWS_REGION\"\n"
	stacks := map[string]any{"a": map[string]any{"vars": map[string]any{"region": "other"}}}
	got, err := plainStackDocuments([]string{document}, []string{"a"}, stacks, stacks)
	require.NoError(t, err)
	assert.Equal(t, "vars:\n  region: '!env AWS_REGION'\n", got[0])
}

func TestProcessYAMLConfigFilesPairsDocumentsWithStacksByName(t *testing.T) {
	// Two stack files with different content: each document must follow its own stack config.
	project := sourcetest.WriteProject(t)
	second := filepath.Join(project.StacksDir, "prod.yaml")
	require.NoError(t, os.WriteFile(second, []byte("vars:\n  stage: prod\ncomponents:\n  terraform:\n    app:\n      vars:\n        region: !env PROD_REGION\n"), 0o600))
	atmosConfig := loadProjectConfig(t, project)

	list, stacks, _, err := ProcessYAMLConfigFiles(&atmosConfig, project.StacksDir, project.ComponentsDir,
		"", "", "", []string{second, project.StackFile}, false, false, false)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for i, name := range []string{"prod", "dev"} {
		var document, expected map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(list[i]), &document))
		encoded, err := yaml.Marshal(stacks[name])
		require.NoError(t, err)
		require.NoError(t, yaml.Unmarshal(encoded, &expected), "compare decoded values, not Go container types")
		assert.Equal(t, expected, document, "document %d is stack %q", i, name)
	}
	assert.Equal(t, "!env PROD_REGION", appVars(t, stacks["prod"].(map[string]any))["region"])
}
