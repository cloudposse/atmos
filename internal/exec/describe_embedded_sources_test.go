package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Compile-time sentinel for the parameters these tests set.
var _ = DescribeComponentParams{File: "", Format: "", Provenance: false, ProvenanceExplicit: false}

// A template that interpolates an unevaluated YAML function embeds its source in larger text.
const embeddedSourcesStack = `vars:
  stage: dev
components:
  terraform:
    app:
      vars:
        tagged: !env DESCRIBE_EMBEDDED_TAG
        embedded: 'prefix-{{ .vars.tagged }}'
`

func newEmbeddedSourcesProject(t *testing.T) string {
	t.Helper()
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()
	t.Cleanup(func() {
		ClearBaseComponentConfigCache()
		ClearMergeContexts()
		ClearLastMergeContext()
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(embeddedSourcesStack), 0o600))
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
	t.Setenv("DESCRIBE_EMBEDDED_TAG", "evaluated")
	return filepath.Join(t.TempDir(), "output.yaml")
}

func TestDescribeComponentShowsEmbeddedFunctionSources(t *testing.T) {
	for _, provenance := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "provenance"}[provenance], func(t *testing.T) {
			output := newEmbeddedSourcesProject(t)

			err := NewDescribeComponentExec().ExecuteDescribeComponentCmd(DescribeComponentParams{
				Component:          "app",
				Stack:              "dev",
				ProcessTemplates:   true,
				Format:             "yaml",
				File:               output,
				Provenance:         provenance,
				ProvenanceExplicit: true,
			})
			require.NoError(t, err)

			content, err := os.ReadFile(output)
			require.NoError(t, err)
			assert.Contains(t, string(content), "embedded: prefix-!env DESCRIBE_EMBEDDED_TAG")
			assert.Contains(t, string(content), `tagged: !env "DESCRIBE_EMBEDDED_TAG"`)
			assert.NotContains(t, string(content), "atmos-yaml-source")
		})
	}
}

func TestDescribeComponentEvaluatesEmbeddedFunctionSources(t *testing.T) {
	output := newEmbeddedSourcesProject(t)

	err := NewDescribeComponentExec().ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component:            "app",
		Stack:                "dev",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Format:               "yaml",
		File:                 output,
		ProvenanceExplicit:   true,
	})
	require.NoError(t, err)

	content, err := os.ReadFile(output)
	require.NoError(t, err)
	// Showing sources happens only in output: the pipeline still evaluates the embedded function.
	assert.Contains(t, string(content), "embedded: prefix-evaluated")
	assert.Contains(t, string(content), "tagged: evaluated")
}
