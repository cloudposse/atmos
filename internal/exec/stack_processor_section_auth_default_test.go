package exec

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestSectionDefaultIdentitySupersedesStackDefault covers the component-type level that sits between the stack and
// the component (https://github.com/cloudposse/atmos/issues/3802): a `terraform:`/`helmfile:` section default
// supersedes the stack default for components of that type, a component default supersedes the section default, a
// type without a section default keeps the stack default, and the same manifest passes `atmos validate stacks`.
func TestSectionDefaultIdentitySupersedesStackDefault(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{
		"stacks",
		filepath.Join("components", "terraform", "vpc"),
		filepath.Join("components", "helmfile", "app"),
		filepath.Join("components", "packer", "ami"),
		filepath.Join("components", "ansible", "web"),
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, sub), 0o755))
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
components:
  terraform:
    base_path: components/terraform
  helmfile:
    base_path: components/helmfile
  packer:
    base_path: components/packer
  ansible:
    base_path: components/ansible
stacks:
  base_path: stacks
  included_paths: ["*"]
  name_template: "{{ .vars.stage }}"
auth:
  identities:
    org-admin:
      kind: aws/user
    prod-admin:
      kind: aws/user
    network-admin:
      kind: aws/user
    prod-deployer:
      kind: aws/user
    ansible-runner:
      kind: aws/user
`), 0o600))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "prod.yaml"), []byte(`vars:
  stage: prod
auth:
  identities:
    org-admin:
      default: true
terraform:
  auth:
    identities:
      prod-admin:
        default: true
helmfile:
  auth:
    identities:
      prod-deployer:
        default: true
ansible:
  auth:
    identities:
      ansible-runner:
        default: true
components:
  terraform:
    tf-inherits-section-default:
      metadata:
        component: vpc
    tf-overrides-section-default:
      metadata:
        component: vpc
      auth:
        identities:
          network-admin:
            default: true
  helmfile:
    helmfile-inherits-section-default:
      metadata:
        component: app
  packer:
    packer-inherits-stack-default:
      metadata:
        component: ami
  ansible:
    ansible-inherits-section-default:
      metadata:
        component: web
`), 0o600))

	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	ClearJsonSchemaCache()
	t.Cleanup(ClearJsonSchemaCache)

	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// The manifest the stack processor accepts must also pass schema validation.
	require.NoError(t, ValidateStacks(&ac))

	for _, tc := range []struct {
		component   string
		wantDefault string
	}{
		{"tf-inherits-section-default", "prod-admin"},
		{"tf-overrides-section-default", "network-admin"},
		{"helmfile-inherits-section-default", "prod-deployer"},
		{"packer-inherits-stack-default", "org-admin"},
		{"ansible-inherits-section-default", "ansible-runner"},
	} {
		t.Run(tc.component, func(t *testing.T) {
			section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
				AtmosConfig: &ac, Component: tc.component, Stack: "prod",
			})
			require.NoError(t, err)

			assert.Equal(t, []string{tc.wantDefault}, defaultIdentities(t, section))
		})
	}
}

// defaultIdentities returns the sorted names of the identities marked `default: true` in a component's merged auth
// section.
func defaultIdentities(t *testing.T, section map[string]any) []string {
	t.Helper()

	authSection, ok := section[cfg.AuthSectionName].(map[string]any)
	require.True(t, ok, "component should have a merged auth section")
	identities, ok := authSection["identities"].(map[string]any)
	require.True(t, ok, "merged auth section should have identities")

	var defaults []string
	for name, raw := range identities {
		if entry, ok := raw.(map[string]any); ok && entry["default"] == true {
			defaults = append(defaults, name)
		}
	}
	sort.Strings(defaults)
	return defaults
}

// TestStackAuthDoesNotReachContainerComponents pins the documented scope of stack-level `auth`: it is merged into the
// built-in component types only. `container` components go through the custom-type pass-through, which merges global
// vars, settings and env but not stack-level `auth`, so it never reaches them. They use their own `auth` block, any
// `auth` inherited from a base component through `metadata.inherits`, and the `auth` section of atmos.yaml.
func TestStackAuthDoesNotReachContainerComponents(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components", "terraform", "vpc"), 0o755))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["*"]
  name_template: "{{ .vars.stage }}"
auth:
  identities:
    org-admin:
      kind: aws/user
    local-admin:
      kind: aws/user
`), 0o600))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(`vars:
  stage: dev
auth:
  identities:
    org-admin:
      default: true
components:
  terraform:
    vpc:
      metadata:
        component: vpc
  container:
    db:
      image: postgres:16
    cache:
      image: redis:7
      auth:
        identities:
          local-admin:
            default: true
    cache-replica:
      metadata:
        inherits: [cache]
`), 0o600))

	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	ClearJsonSchemaCache()
	t.Cleanup(ClearJsonSchemaCache)

	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	require.NoError(t, ValidateStacks(&ac))

	stacksMap, _, _, err := FindStacksMap(&ac, false)
	require.NoError(t, err)
	stackSection, ok := stacksMap["dev"].(map[string]any)
	require.True(t, ok, "stack 'dev' should be processed")
	components, ok := stackSection[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok, "stack should have components")

	// Prerequisite: the built-in type inherits the stack default.
	terraformComponents, ok := components[cfg.TerraformSectionName].(map[string]any)
	require.True(t, ok)
	vpc, ok := terraformComponents["vpc"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"org-admin"}, defaultIdentities(t, vpc))

	containerComponents, ok := components[cfg.ContainerSectionName].(map[string]any)
	require.True(t, ok, "stack should have container components")

	db, ok := containerComponents["db"].(map[string]any)
	require.True(t, ok)
	// The container shows the identities of atmos.yaml, as every component type does, but not the stack default.
	assert.Empty(t, defaultIdentities(t, db), "a container component must not inherit stack-level auth")

	cache, ok := containerComponents["cache"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"local-admin"}, defaultIdentities(t, cache), "a container component keeps its own auth")

	replica, ok := containerComponents["cache-replica"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"local-admin"}, defaultIdentities(t, replica),
		"a container component inherits auth from a base named in metadata.inherits, but still not the stack default")
}
