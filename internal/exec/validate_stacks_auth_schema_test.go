package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// newAuthSchemaValidationConfig writes one stack manifest into a temporary project and returns a
// configuration that validates exactly that manifest against the embedded manifest schema (no
// `schemas.atmos.manifest` override), mirroring `atmos validate stacks`.
func newAuthSchemaValidationConfig(t *testing.T, manifest string) *schema.AtmosConfiguration {
	t.Helper()

	root := t.TempDir()
	stacksDir := filepath.Join(root, "stacks")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))

	manifestPath := filepath.Join(stacksDir, "prod.yaml")
	require.NoError(t, os.WriteFile(manifestPath, []byte(manifest), 0o600))

	ClearJsonSchemaCache()
	t.Cleanup(ClearJsonSchemaCache)

	return &schema.AtmosConfiguration{
		BasePath:                      root,
		BasePathAbsolute:              root,
		StacksBaseAbsolutePath:        stacksDir,
		TerraformDirAbsolutePath:      filepath.Join(root, "components", "terraform"),
		StackConfigFilesAbsolutePaths: []string{manifestPath},
	}
}

// TestValidateStacks_StackAndSectionLevelAuth reproduces https://github.com/cloudposse/atmos/issues/3802:
// `atmos validate stacks` must accept `auth` at the stack level and in every component-type
// section the stack processor merges it from, and still reject malformed auth.
func TestValidateStacks_StackAndSectionLevelAuth(t *testing.T) {
	valid := []struct {
		name     string
		manifest string
	}{
		{
			name: "terraform section auth (issue reproduction)",
			manifest: `terraform:
  auth:
    identities:
      prod-admin:
        default: true
components:
  terraform:
    vpc:
      vars:
        name: vpc
`,
		},
		{
			name: "top-level auth",
			manifest: `auth:
  identities:
    prod-admin:
      default: true
components:
  terraform:
    vpc:
      vars:
        name: vpc
`,
		},
		{
			name: "helmfile, packer and kubernetes section auth",
			manifest: `helmfile:
  auth:
    identities:
      prod-admin:
        default: true
packer:
  auth:
    identities:
      prod-builder:
        default: true
kubernetes:
  auth:
    identities:
      prod-deployer:
        default: true
`,
		},
		{
			name: "ansible section auth and ansible components",
			manifest: `ansible:
  auth:
    identities:
      prod-admin:
        default: true
  vars:
    region: us-east-2
components:
  ansible:
    hello-world:
      vars:
        app_name: my-app
      settings:
        ansible:
          playbook: site.yml
          inventory: inventory.ini
`,
		},
	}

	for _, tt := range valid {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			config := newAuthSchemaValidationConfig(t, tt.manifest)
			require.NoError(t, ValidateStacks(config))
		})
	}

	invalid := []struct {
		name     string
		manifest string
		contains string
	}{
		{
			name: "non-boolean required in section auth",
			manifest: `terraform:
  auth:
    identities:
      prod-admin:
        kind: aws/assume-role
        required: "yes"
`,
			contains: "required",
		},
		{
			name: "unknown key in the terraform section",
			manifest: `terraform:
  bogus: true
`,
			contains: "bogus",
		},
		{
			name: "unknown key in an ansible component",
			manifest: `components:
  ansible:
    hello-world:
      playbook: site.yml
`,
			contains: "playbook",
		},
	}

	for _, tt := range invalid {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			config := newAuthSchemaValidationConfig(t, tt.manifest)
			err := ValidateStacks(config)
			require.Error(t, err)
			require.Contains(t, err.Error(), "prod.yaml")
			require.Contains(t, err.Error(), tt.contains)
		})
	}
}
