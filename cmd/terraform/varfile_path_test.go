package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeDeprecatedVarfileFixture creates a project whose only stack component, `vpc-dev`, is derived
// from the `vpc` Terraform folder, so the folder name is not itself a component in the stack.
func writeDeprecatedVarfileFixture(t *testing.T) (projectDir, componentDir string) {
	t.Helper()

	projectDir = t.TempDir()
	componentDir = filepath.Join(projectDir, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "stacks"), 0o755))

	atmosYAML := `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
    auto_generate_backend_file: false
stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"
  name_template: "{{ .vars.stage }}"
`
	stackYAML := `vars:
  stage: dev
components:
  terraform:
    vpc-dev:
      metadata:
        component: vpc
      vars:
        name: derived-vpc
`
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "atmos.yaml"), []byte(atmosYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "stacks", "dev.yaml"), []byte(stackYAML), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(componentDir, "main.tf"), []byte("variable \"name\" {}\n"), 0o600))

	t.Setenv("ATMOS_CLI_CONFIG_PATH", projectDir)
	t.Setenv("ATMOS_BASE_PATH", projectDir)
	return projectDir, componentDir
}

func readDeprecatedVarfile(t *testing.T, path string) map[string]any {
	t.Helper()

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	vars := map[string]any{}
	require.NoError(t, json.Unmarshal(content, &vars))
	return vars
}

// TestExecuteVarfileGeneration_ResolvesPathArgument verifies that the deprecated `terraform varfile`
// and `terraform write varfile` handlers resolve `.` to the Atmos component in the stack that uses
// the current folder, the same way `terraform generate varfile` does.
func TestExecuteVarfileGeneration_ResolvesPathArgument(t *testing.T) {
	_, componentDir := writeDeprecatedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")
	t.Chdir(componentDir)

	err := ExecuteVarfileGeneration(&VarfileConfig{Component: ".", Stack: "dev", File: outFile})
	require.NoError(t, err)

	assert.Equal(t, "derived-vpc", readDeprecatedVarfile(t, outFile)["name"])
}

// TestExecuteVarfileGeneration_ComponentNameIsNotResolvedAsPath verifies that a plain component
// name is used as is.
func TestExecuteVarfileGeneration_ComponentNameIsNotResolvedAsPath(t *testing.T) {
	writeDeprecatedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")

	err := ExecuteVarfileGeneration(&VarfileConfig{Component: "vpc-dev", Stack: "dev", File: outFile})
	require.NoError(t, err)

	assert.Equal(t, "derived-vpc", readDeprecatedVarfile(t, outFile)["name"])
}

// TestExecuteVarfileGeneration_PathOutsideComponentsFails verifies that a path that is not a
// component folder returns an error instead of generating a varfile.
func TestExecuteVarfileGeneration_PathOutsideComponentsFails(t *testing.T) {
	projectDir, _ := writeDeprecatedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")
	t.Chdir(filepath.Join(projectDir, "stacks"))

	err := ExecuteVarfileGeneration(&VarfileConfig{Component: ".", Stack: "dev", File: outFile})
	require.Error(t, err)
	assert.NoFileExists(t, outFile)
}
