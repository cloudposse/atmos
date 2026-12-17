package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/schema"
)

// abstractAndRealStacks holds a real component and an abstract base, both with a source.
func abstractAndRealStacks() map[string]any {
	return map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"aws/cloudformation": map[string]any{
					"base": map[string]any{
						"metadata": map[string]any{"type": "abstract"},
						"source":   map[string]any{"uri": "s3://templates/base.yaml", "version": "1.0"},
					},
					"app": map[string]any{
						"metadata": map[string]any{"component": "base", "type": "real"},
						"source":   map[string]any{"uri": "s3://templates/app.yaml", "version": "1.0"},
					},
				},
			},
		},
	}
}

// Abstract components are inheritance bases that are never provisioned, so
// `source list` omits them, with or without --stack.
func TestSourceList_SkipsAbstractComponents(t *testing.T) {
	stacks := abstractAndRealStacks()

	single := extractSourcesFromStack(stacks, "dev", "aws/cloudformation")
	require.Len(t, single, 1)
	assert.Equal(t, "app", single[0][keyComponent])
	assert.Equal(t, "s3://templates/app.yaml", single[0][keyURI])

	all := extractSourcesFromAllStacks(stacks, "aws/cloudformation")
	require.Len(t, all, 1)
	assert.Equal(t, "app", all[0][keyComponent])
	assert.Equal(t, "dev", all[0][keyStack])
}

func TestIsAbstractComponent(t *testing.T) {
	assert.True(t, isAbstractComponent(map[string]any{"metadata": map[string]any{"type": "abstract"}}))
	assert.False(t, isAbstractComponent(map[string]any{"metadata": map[string]any{"type": "real"}}))
	assert.False(t, isAbstractComponent(map[string]any{"metadata": map[string]any{}}))
	assert.False(t, isAbstractComponent(map[string]any{}))
}

// `source list` renders Go templates (but not YAML functions) so URIs built from
// stack variables show their real values.
func TestFetchAndFilterListSources_RendersTemplates(t *testing.T) {
	original := executeDescribeStacksFunc
	t.Cleanup(func() { executeDescribeStacksFunc = original })

	var gotTemplates, gotFunctions bool
	var gotPaths [][]string
	executeDescribeStacksFunc = func(atmosConfig *schema.AtmosConfiguration, _ string, _, componentTypes, _ []string,
		_, processTemplates, processYamlFunctions, _ bool, _ []string, _ auth.AuthManager,
	) (map[string]any, error) {
		gotTemplates, gotFunctions = processTemplates, processYamlFunctions
		gotPaths = atmosConfig.ListEvaluationPaths
		assert.Equal(t, []string{"aws/cloudformation"}, componentTypes)
		return abstractAndRealStacks(), nil
	}

	caller := &schema.AtmosConfiguration{}
	sources, err := fetchAndFilterListSources(&listOptions{stack: "dev", componentType: "aws/cloudformation"}, caller)
	require.NoError(t, err)
	assert.Equal(t, sourceEvaluationPaths(), gotPaths, "rendering must be limited to the source sections")
	assert.Nil(t, caller.ListEvaluationPaths, "the caller's configuration must not be modified")
	assert.True(t, gotTemplates, "Go templates must be rendered")
	assert.False(t, gotFunctions, "YAML functions must not be evaluated")
	require.Len(t, sources, 1)
	assert.Equal(t, "app", sources[0][keyComponent])
}

// `source describe` and `source pull` read the component with Go templates rendered.
func TestExecuteDescribeTypedComponentDefault_RendersTemplates(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(name, content string) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("atmos.yaml", `base_path: "./"
components:
  "aws/cloudformation":
    base_path: "components/cloudformation"
stacks:
  base_path: "stacks"
  included_paths:
    - "*.yaml"
  name_template: "{{ .vars.stage }}"
`)
	writeFile(filepath.Join("stacks", "dev.yaml"), `vars:
  stage: dev
  namespace: acme
components:
  aws/cloudformation:
    app:
      stack_name: app
      source:
        uri: "s3://{{ .vars.namespace }}-templates/app.yaml"
        version: "1.0"
`)
	t.Chdir(dir)

	section, err := executeDescribeTypedComponentDefault("aws/cloudformation", "app", "dev")
	require.NoError(t, err)
	src, ok := section["source"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "s3://acme-templates/app.yaml", src["uri"])
}

// An unrelated deployment input that fails to render must not block `source describe`
// or `source pull` from reading an independent, literal source.
func TestExecuteDescribeTypedComponentDefault_IgnoresUnrelatedFailingValues(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(name, content string) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	writeFile("atmos.yaml", `base_path: "./"
components:
  "aws/cloudformation":
    base_path: "components/cloudformation"
stacks:
  base_path: "stacks"
  included_paths:
    - "*.yaml"
  name_template: "{{ .vars.stage }}"
`)
	writeFile(filepath.Join("stacks", "dev.yaml"), `vars:
  stage: dev
components:
  aws/cloudformation:
    app:
      stack_name: app
      vars:
        vpc_id: '{{ fail "dependency unavailable" }}'
      source:
        uri: "s3://templates/app.yaml"
        version: "1.0"
`)
	t.Chdir(dir)

	section, err := executeDescribeTypedComponentDefault("aws/cloudformation", "app", "dev")
	require.NoError(t, err)
	src, ok := section["source"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "s3://templates/app.yaml", src["uri"])
}
