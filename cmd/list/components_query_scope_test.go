package list

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/list/filter"
)

// writeQueryTemplateProject writes a project whose component has a templated metadata label
// and a templated var, both rendered from settings that no default column shows.
func writeQueryTemplateProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"atmos.yaml": `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
stacks:
  base_path: "stacks"
  included_paths:
    - "*.yaml"
  name_template: "{{ .vars.stage }}"
templates:
  settings:
    enabled: true
`,
		filepath.Join("stacks", "dev.yaml"): `vars:
  stage: dev
components:
  terraform:
    app:
      settings:
        owner: us-east-1
      metadata:
        labels:
          region: '{{ .settings.owner }}'
      vars:
        region: '{{ .settings.owner }}'
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components", "terraform", "app"), 0o755))
	return dir
}

// TestInitAndExtractComponents_QueryReadsEvaluatedRowFields verifies that the default
// evaluation scope (the columns' paths plus metadata) renders every field a --query can read.
// Unique-component rows are built from metadata only, so a templated metadata label is
// rendered before the query sees it, and per-stack vars are never part of a row.
func TestInitAndExtractComponents_QueryReadsEvaluatedRowFields(t *testing.T) {
	initExecutorTestIO(t)
	t.Chdir(writeQueryTemplateProject(t))

	cmd := newCmdWithListParser("components", componentsParser.RegisterFlags)
	require.NoError(t, cmd.Flags().Set("identity", "false"))
	opts := &ComponentsOptions{
		Format:           "json",
		Query:            `select(.metadata.labels.region == "us-east-1")`,
		ProcessTemplates: true,
	}

	result, err := initAndExtractComponents(cmd, []string{}, opts)
	require.NoError(t, err)
	require.Len(t, result.components, 1)
	row := result.components[0]
	assert.Equal(t, "app", row["component"])

	metadata, ok := row["metadata"].(map[string]any)
	require.True(t, ok, "the row must carry metadata")
	labels, ok := metadata["labels"].(map[string]any)
	require.True(t, ok, "the row must carry metadata labels")
	assert.Equal(t, "us-east-1", labels["region"], "a templated metadata field must be rendered under the default scope")
	assert.NotContains(t, row, "vars", "unique-component rows carry no per-stack vars")

	queryFilter, err := filter.NewYQSelectFilter(opts.Query, result.atmosConfig)
	require.NoError(t, err)
	selected, err := queryFilter.Apply(result.components)
	require.NoError(t, err)
	assert.Len(t, selected, 1, "the query must keep the component")
}
