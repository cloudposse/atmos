package generate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// writeDerivedVarfileFixture creates a project whose only stack component, `vpc-dev`, is derived
// from the `vpc` Terraform folder, so the folder name is not itself a component in the stack.
func writeDerivedVarfileFixture(t *testing.T) (projectDir, componentDir string) {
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

// newVarfileTestCommand builds a varfile command under a parent that carries the inherited
// --dry-run flag, as the terraform command does.
func newVarfileTestCommand(t *testing.T) (*cobra.Command, *cobra.Command) {
	t.Helper()

	parent := &cobra.Command{Use: "terraform"}
	parent.PersistentFlags().Bool("dry-run", false, "Dry run")
	child := &cobra.Command{Use: "varfile"}
	varfileParser.RegisterFlags(child)
	parent.AddCommand(child)
	return parent, child
}

func runVarfileTestCommand(t *testing.T, args []string, flagValues map[string]string, dryRun bool) error {
	t.Helper()

	// Other tests in this package set global Viper overrides; clear them so the values below win.
	v := viper.GetViper()
	clearOverrides := func() {
		for _, key := range []string{"stack", "file", "dry-run"} {
			v.Set(key, nil)
		}
	}
	clearOverrides()
	t.Cleanup(clearOverrides)

	parent, child := newVarfileTestCommand(t)
	for name, value := range flagValues {
		v.Set(name, value)
	}
	// --dry-run reaches the command only through the inherited flag binding.
	if dryRun {
		require.NoError(t, parent.PersistentFlags().Set("dry-run", "true"))
	}
	return varfileCmd.RunE(child, args)
}

func readVarfile(t *testing.T, path string) map[string]any {
	t.Helper()

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	vars := map[string]any{}
	require.NoError(t, json.Unmarshal(content, &vars))
	return vars
}

// TestVarfileCmd_ResolvesCurrentDirectoryToStackComponent verifies that `.` resolves to the Atmos
// component in the stack that uses the current folder, not to the folder name.
func TestVarfileCmd_ResolvesCurrentDirectoryToStackComponent(t *testing.T) {
	_, componentDir := writeDerivedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")
	t.Chdir(componentDir)

	err := runVarfileTestCommand(t, []string{"."}, map[string]string{"stack": "dev", "file": outFile}, false)
	require.NoError(t, err)

	assert.Equal(t, "derived-vpc", readVarfile(t, outFile)["name"])
}

// TestVarfileCmd_ComponentNameIsNotResolvedAsPath verifies that a plain component name is used as is.
func TestVarfileCmd_ComponentNameIsNotResolvedAsPath(t *testing.T) {
	writeDerivedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")

	err := runVarfileTestCommand(t, []string{"vpc-dev"}, map[string]string{"stack": "dev", "file": outFile}, false)
	require.NoError(t, err)

	assert.Equal(t, "derived-vpc", readVarfile(t, outFile)["name"])
}

// TestVarfileCmd_PathOutsideComponentsFails verifies that a path that is not a component folder
// returns an error instead of generating a varfile.
func TestVarfileCmd_PathOutsideComponentsFails(t *testing.T) {
	projectDir, _ := writeDerivedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")
	t.Chdir(filepath.Join(projectDir, "stacks"))

	err := runVarfileTestCommand(t, []string{"."}, map[string]string{"stack": "dev", "file": outFile}, false)
	require.Error(t, err)
	assert.NoFileExists(t, outFile)
}

// TestVarfileCmd_DryRunDoesNotWriteVarfile verifies that the inherited --dry-run flag reaches
// varfile generation.
func TestVarfileCmd_DryRunDoesNotWriteVarfile(t *testing.T) {
	writeDerivedVarfileFixture(t)
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")

	err := runVarfileTestCommand(t, []string{"vpc-dev"}, map[string]string{"stack": "dev", "file": outFile}, true)
	require.NoError(t, err)

	assert.NoFileExists(t, outFile)
}

// TestVarfileCmd_MissingStackFailsWithoutPrompting verifies that, with no --stack and no interactive
// terminal, both a path argument and a component name end in a missing-stack error and write nothing.
func TestVarfileCmd_MissingStackFailsWithoutPrompting(t *testing.T) {
	projectDir, componentDir := writeDerivedVarfileFixture(t)
	t.Chdir(componentDir)
	_ = projectDir
	// An exported ATMOS_STACK would supply a stack through the environment fallback.
	t.Setenv("ATMOS_STACK", "")

	for _, arg := range []string{".", "vpc-dev"} {
		t.Run(arg, func(t *testing.T) {
			outFile := filepath.Join(t.TempDir(), "out.tfvars.json")
			err := runVarfileTestCommand(t, []string{arg}, map[string]string{"file": outFile}, false)
			require.ErrorIs(t, err, errUtils.ErrMissingStack)
			assert.NoFileExists(t, outFile)
		})
	}
}

// TestVarfileCmd_InvalidConfigFails verifies that a configuration that cannot be loaded is returned
// as an error instead of generating a varfile.
func TestVarfileCmd_InvalidConfigFails(t *testing.T) {
	projectDir, _ := writeDerivedVarfileFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "atmos.yaml"), []byte("base_path: [unterminated\n"), 0o600))
	outFile := filepath.Join(t.TempDir(), "out.tfvars.json")

	err := runVarfileTestCommand(t, []string{"vpc-dev"}, map[string]string{"stack": "dev", "file": outFile}, false)
	require.Error(t, err)
	assert.NoFileExists(t, outFile)
}
