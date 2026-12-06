package stack

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource/sourcetest"
	"github.com/cloudposse/atmos/pkg/schema"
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

	got, err := plainYAMLDocuments([]string{untagged, tagged})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, untagged, got[0], "a document without custom tags is returned byte for byte")
	assert.Equal(t, "vars:\n  region: '!env AWS_REGION'\n  labels: '!ci.labels [a, b]'\n", got[1])

	got, err = plainYAMLDocuments(nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	_, err = plainYAMLDocuments([]string{"vars: [unclosed"})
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
