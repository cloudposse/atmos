package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the parameters these tests set.
var (
	_ = DescribeComponentParams{Query: "", File: "", Format: "", ProcessYamlFunctions: false}
	_ = DescribeStacksArgs{Query: "", File: "", Format: "", ProcessYamlFunctions: false}
)

const queryTagsStack = `vars:
  stage: dev
components:
  terraform:
    app:
      vars:
        tagged: !env DESCRIBE_QUERY_TAG
        quoted: "!env DESCRIBE_QUERY_TAG"
        list:
          - !env DESCRIBE_QUERY_TAG
          - plain
`

// The query result of the stack above with functions not evaluated: the explicit tags stay tags
// and the authored quoted string stays a quoted string, as in the output without a query.
const queryTagsVars = `list:
  - !env "DESCRIBE_QUERY_TAG"
  - plain
quoted: '!env DESCRIBE_QUERY_TAG'
stage: dev
tagged: !env "DESCRIBE_QUERY_TAG"
`

// newQueryTagsProject writes a project with one stack and returns a file for command output.
func newQueryTagsProject(t *testing.T) string {
	t.Helper()
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()
	t.Cleanup(func() {
		ClearBaseComponentConfigCache()
		ClearFileContentCache()
	})

	dir := t.TempDir()
	atmosYAML := `base_path: "."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_template: "{{ .vars.stage }}"
`
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components", "terraform", "app"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(queryTagsStack), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "components", "terraform", "app", "main.tf"), []byte("variable \"tagged\" {}\n"), 0o600))

	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	// The ATMOS_STACKS_* and component path variables override atmos.yaml; pin them to the
	// project's values so a developer's environment cannot change which stacks are loaded.
	t.Setenv("ATMOS_STACKS_BASE_PATH", "stacks")
	t.Setenv("ATMOS_STACKS_INCLUDED_PATHS", "*.yaml")
	t.Setenv("ATMOS_STACKS_EXCLUDED_PATHS", "")
	t.Setenv("ATMOS_STACKS_NAME_PATTERN", "")
	t.Setenv("ATMOS_STACKS_NAME_TEMPLATE", "{{ .vars.stage }}")
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_BASE_PATH", filepath.Join("components", "terraform"))
	t.Setenv("DESCRIBE_QUERY_TAG", "evaluated")
	return filepath.Join(t.TempDir(), "output")
}

func readOutput(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	return string(content)
}

func TestDescribeComponentQueryKeepsFunctionTags(t *testing.T) {
	output := newQueryTagsProject(t)

	run := func(query, format string) string {
		t.Helper()
		err := NewDescribeComponentExec().ExecuteDescribeComponentCmd(DescribeComponentParams{
			Component: "app",
			Stack:     "dev",
			Query:     query,
			Format:    format,
			File:      output,
		})
		require.NoError(t, err)
		return readOutput(t, output)
	}

	assert.Equal(t, queryTagsVars, run(".vars", "yaml"))

	json := run(".vars", "json")
	assert.Contains(t, json, `"tagged": "!env DESCRIBE_QUERY_TAG"`)
	assert.Contains(t, json, `"quoted": "!env DESCRIBE_QUERY_TAG"`)
	assert.NotContains(t, json, "atmos-yaml-source")
}

func TestDescribeComponentQueryEvaluatesFunctions(t *testing.T) {
	output := newQueryTagsProject(t)

	err := NewDescribeComponentExec().ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component:            "app",
		Stack:                "dev",
		ProcessYamlFunctions: true,
		Query:                ".vars",
		Format:               "yaml",
		File:                 output,
	})
	require.NoError(t, err)
	// An evaluated tag is a value; the authored quoted string is still never evaluated.
	assert.Equal(t, "list:\n  - evaluated\n  - plain\nquoted: '!env DESCRIBE_QUERY_TAG'\nstage: dev\ntagged: evaluated\n",
		readOutput(t, output))
}

func TestDescribeStacksQueryKeepsFunctionTags(t *testing.T) {
	output := newQueryTagsProject(t)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	err = NewDescribeStacksExec().Execute(&atmosConfig, &DescribeStacksArgs{
		Query:  ".dev.components.terraform.app.vars",
		Format: "yaml",
		File:   output,
	})
	require.NoError(t, err)
	assert.Equal(t, queryTagsVars, readOutput(t, output))
}
