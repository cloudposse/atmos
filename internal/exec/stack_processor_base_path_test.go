package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

const trackFixtureAtmosYAML = `base_path: "."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  excluded_paths: ["catalog/**"]
  name_pattern: "{stage}"
`

const trackFixtureBackend = `terraform:
  backend_type: s3
  backend:
    s3: {bucket: b, region: us-east-1}
`

// writeTrackFixture writes a project with a plain stack (dev), a stack on the prod track, and a stack
// (beta) that selects its track with a templated `metadata.component` from an imported catalog.
func writeTrackFixture(t *testing.T, extra map[string]string) string {
	t.Helper()

	root := t.TempDir()
	files := map[string]string{
		"atmos.yaml": trackFixtureAtmosYAML,
		filepath.Join("components", "terraform", "vpc", "main.tf"):         "",
		filepath.Join("components", "terraform", "prod", "vpc", "main.tf"): "",
		filepath.Join("components", "terraform", "beta", "vpc", "main.tf"): "",
		filepath.Join("stacks", "dev.yaml"): "vars:\n  stage: dev\n" + trackFixtureBackend +
			"components:\n  terraform:\n    vpc:\n      vars: {}\n",
		filepath.Join("stacks", "prod.yaml"): "vars:\n  stage: prod\n" + trackFixtureBackend +
			"components:\n  terraform:\n    base_path: components/terraform/prod\n" +
			"    vpc:\n      vars: {}\n" +
			"    vpc-blue:\n      metadata:\n        component: vpc\n      vars: {}\n",
		filepath.Join("stacks", "beta.yaml"): "import: [catalog/net]\nvars:\n  stage: beta\nsettings:\n  track: beta\n" +
			trackFixtureBackend,
		filepath.Join("stacks", "catalog", "net.yaml"): "components:\n  terraform:\n    net:\n      metadata:\n" +
			"        name: net\n        component: '{{ .settings.track }}/vpc'\n" +
			"    net-unnamed:\n      metadata:\n        component: '{{ .settings.track }}/vpc'\n",
	}
	for name, content := range extra {
		files[name] = content
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

func initTrackFixtureConfig(t *testing.T, root string) schema.AtmosConfiguration {
	t.Helper()

	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_BASE_PATH", root)
	atmosConfig, err := config.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return atmosConfig
}

func processTrackComponent(t *testing.T, atmosConfig *schema.AtmosConfiguration, component, stack string) schema.ConfigAndStacksInfo {
	t.Helper()

	info, err := ProcessStacks(atmosConfig, schema.ConfigAndStacksInfo{
		ComponentFromArg: component,
		ComponentType:    "terraform",
		Stack:            stack,
	}, true, true, true, nil, nil)
	require.NoError(t, err)
	return info
}

func TestStackBasePath_ChangesOnlyTheComponentDirectory(t *testing.T) {
	root := writeTrackFixture(t, nil)
	atmosConfig := initTrackFixtureConfig(t, root)

	tests := []struct {
		name               string
		component          string
		stack              string
		wantDir            []string
		wantWorkspace      string
		wantKeyPrefix      string
		wantComponent      string
		wantVarfile        string
		wantPlanfile       string
		wantBasePathInSect bool
	}{
		{
			name: "plain stack", component: "vpc", stack: "dev",
			wantDir:       []string{"components", "terraform", "vpc"},
			wantWorkspace: "dev", wantKeyPrefix: "vpc", wantComponent: "vpc",
			wantVarfile: "dev-vpc.terraform.tfvars.json", wantPlanfile: "dev-vpc.planfile",
		},
		{
			name: "stack on the prod track", component: "vpc", stack: "prod",
			wantDir:       []string{"components", "terraform", "prod", "vpc"},
			wantWorkspace: "prod", wantKeyPrefix: "vpc", wantComponent: "vpc",
			wantVarfile: "prod-vpc.terraform.tfvars.json", wantPlanfile: "prod-vpc.planfile",
			wantBasePathInSect: true,
		},
		{
			name: "derived component on the prod track", component: "vpc-blue", stack: "prod",
			wantDir:       []string{"components", "terraform", "prod", "vpc"},
			wantWorkspace: "prod-vpc-blue", wantKeyPrefix: "vpc", wantComponent: "vpc",
			wantVarfile: "prod-vpc-blue.terraform.tfvars.json", wantPlanfile: "prod-vpc-blue.planfile",
			wantBasePathInSect: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			info := processTrackComponent(t, &atmosConfig, tc.component, tc.stack)

			dir := constructTerraformComponentWorkingDir(&atmosConfig, &info)
			assert.Equal(t, filepath.Join(append([]string{root}, tc.wantDir...)...), filepath.Clean(dir))

			// Identity is the same as without a stack base path.
			assert.Equal(t, tc.wantWorkspace, info.TerraformWorkspace)
			assert.Equal(t, tc.wantComponent, info.ComponentSection["component"])
			assert.Equal(t, tc.wantVarfile, constructTerraformComponentVarfileName(&info))
			assert.Equal(t, tc.wantPlanfile, constructTerraformComponentPlanfileName(&info))

			backend, ok := info.ComponentSection["backend"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tc.wantKeyPrefix, backend["workspace_key_prefix"])

			_, hasBasePath := info.ComponentSection["base_path"]
			assert.Equal(t, tc.wantBasePathInSect, hasBasePath)
		})
	}
}

func TestStackBasePath_DescribeStacksComponentPath(t *testing.T) {
	root := writeTrackFixture(t, nil)
	atmosConfig := initTrackFixtureConfig(t, root)

	stacks, err := ExecuteDescribeStacks(&atmosConfig, "", nil, nil, nil, false, true, true, false, nil, nil)
	require.NoError(t, err)

	componentPath := func(stack, component string) any {
		t.Helper()
		section := stacks[stack].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)[component].(map[string]any)
		return section["component_info"].(map[string]any)["component_path"]
	}

	assert.Equal(t, "components/terraform/vpc", filepath.ToSlash(componentPath("dev", "vpc").(string)))
	assert.Equal(t, "components/terraform/prod/vpc", filepath.ToSlash(componentPath("prod", "vpc").(string)))
	assert.Equal(t, "components/terraform/prod/vpc", filepath.ToSlash(componentPath("prod", "vpc-blue").(string)))
	// A templated metadata.component is rendered before the component path is computed.
	assert.Equal(t, "components/terraform/beta/vpc", filepath.ToSlash(componentPath("beta", "net").(string)))
	assert.Equal(t, "components/terraform/beta/vpc", filepath.ToSlash(componentPath("beta", "net-unnamed").(string)))

	// The setting is not reported as a component.
	assert.NotContains(t, stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"], "base_path")
}

func TestStackBasePath_TemplatedMetadataComponent(t *testing.T) {
	root := writeTrackFixture(t, nil)
	atmosConfig := initTrackFixtureConfig(t, root)

	for _, component := range []string{"net", "net-unnamed"} {
		t.Run(component, func(t *testing.T) {
			info := processTrackComponent(t, &atmosConfig, component, "beta")
			dir := constructTerraformComponentWorkingDir(&atmosConfig, &info)
			assert.Equal(t, filepath.Join(root, "components", "terraform", "beta", "vpc"), filepath.Clean(dir))
			assert.Equal(t, "beta", info.TerraformWorkspace[:4])
		})
	}

	// metadata.name keeps the state key stable across tracks.
	info := processTrackComponent(t, &atmosConfig, "net", "beta")
	backend := info.ComponentSection["backend"].(map[string]any)
	assert.Equal(t, "net", backend["workspace_key_prefix"])
}

func TestStackBasePath_ComponentNamedBasePath(t *testing.T) {
	root := writeTrackFixture(t, map[string]string{
		filepath.Join("components", "terraform", "base_path", "main.tf"): "",
		filepath.Join("stacks", "qa.yaml"): "vars:\n  stage: qa\n" + trackFixtureBackend +
			"components:\n  terraform:\n    base_path:\n      vars: {}\n",
	})
	atmosConfig := initTrackFixtureConfig(t, root)

	info := processTrackComponent(t, &atmosConfig, "base_path", "qa")
	dir := constructTerraformComponentWorkingDir(&atmosConfig, &info)
	assert.Equal(t, filepath.Join(root, "components", "terraform", "base_path"), filepath.Clean(dir))
}

func TestStackBasePath_InvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "outside the terraform base path", value: "components/helmfile"},
		{name: "empty", value: `""`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeTrackFixture(t, map[string]string{
				filepath.Join("stacks", "qa.yaml"): "vars:\n  stage: qa\n" + trackFixtureBackend +
					"components:\n  terraform:\n    base_path: " + tc.value + "\n    vpc:\n      vars: {}\n",
			})
			atmosConfig := initTrackFixtureConfig(t, root)

			_, err := ProcessStacks(&atmosConfig, schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				ComponentType:    "terraform",
				Stack:            "qa",
			}, true, true, true, nil, nil)
			assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
		})
	}
}

func TestApplyTerraformStackBasePath(t *testing.T) {
	root := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{
		BasePathAbsolute:         root,
		TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform"),
	}

	t.Run("terraform component on a track", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{
			ComponentType:         "terraform",
			ComponentFolderPrefix: "network",
			ComponentSection:      map[string]any{"base_path": "components/terraform/prod"},
		}
		require.NoError(t, applyTerraformStackBasePath(atmosConfig, info))
		assert.Equal(t, "prod/network", info.ComponentFolderPrefix)
	})

	t.Run("other component types are unchanged", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{
			ComponentType:    "helmfile",
			ComponentSection: map[string]any{"base_path": "components/terraform/prod"},
		}
		require.NoError(t, applyTerraformStackBasePath(atmosConfig, info))
		assert.Empty(t, info.ComponentFolderPrefix)
	})

	t.Run("invalid value", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{
			ComponentType:    "terraform",
			Stack:            "qa",
			ComponentSection: map[string]any{"base_path": "elsewhere"},
		}
		err := applyTerraformStackBasePath(atmosConfig, info)
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
		assert.Contains(t, err.Error(), "qa")
	})
}
