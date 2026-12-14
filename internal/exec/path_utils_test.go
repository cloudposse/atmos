package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestConstructTerraformComponentWorkingDir_WithWorkdirPath tests workdir path resolution.

// TestConstructHelmfileComponentWorkingDir_WithWorkdirPath tests workdir path resolution for helmfile.
func TestConstructHelmfileComponentWorkingDir_WithWorkdirPath(t *testing.T) {
	t.Parallel()

	// Test workdir path takes precedence (returned verbatim from config).
	workdirPath := filepath.Join("workdir", "helmfile", "dev-nginx")
	atmosConfig := schema.AtmosConfiguration{
		BasePath: "base",
		Components: schema.Components{
			Helmfile: schema.Helmfile{
				BasePath: filepath.Join("components", "helmfile"),
			},
		},
	}
	info := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "",
		FinalComponent:        "nginx",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirPath,
		},
	}
	got := constructHelmfileComponentWorkingDir(&atmosConfig, &info)
	assert.Equal(t, workdirPath, got)

	// Test standard path when no workdir.
	info2 := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "",
		FinalComponent:        "nginx",
		ComponentSection:      map[string]any{},
	}
	got2 := constructHelmfileComponentWorkingDir(&atmosConfig, &info2)
	assert.Equal(t, filepath.Join("base", "components", "helmfile", "nginx"), got2)
}

// TestConstructPackerComponentWorkingDir_WithWorkdirPath tests workdir path resolution for packer.
func TestConstructPackerComponentWorkingDir_WithWorkdirPath(t *testing.T) {
	t.Parallel()

	// Test workdir path takes precedence (returned verbatim from config).
	workdirPath := filepath.Join("workdir", "packer", "dev-ami")
	atmosConfig := schema.AtmosConfiguration{
		BasePath: "base",
		Components: schema.Components{
			Packer: schema.Packer{
				BasePath: filepath.Join("components", "packer"),
			},
		},
	}
	info := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "",
		FinalComponent:        "ami",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirPath,
		},
	}
	got := constructPackerComponentWorkingDir(&atmosConfig, &info)
	assert.Equal(t, workdirPath, got)

	// Test standard path when no workdir.
	info2 := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "",
		FinalComponent:        "ami",
		ComponentSection:      map[string]any{},
	}
	got2 := constructPackerComponentWorkingDir(&atmosConfig, &info2)
	assert.Equal(t, filepath.Join("base", "components", "packer", "ami"), got2)
}

func TestConstructPackerComponentVarfileName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info schema.ConfigAndStacksInfo
		want string
	}{
		{
			name: "with empty component folder prefix",
			info: schema.ConfigAndStacksInfo{
				ContextPrefix: "dev",
				Component:     "example",
			},
			want: "dev-example.packer.vars.json",
		},
		{
			name: "with component folder prefix",
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:                 "prod",
				Component:                     "webapp",
				ComponentFolderPrefixReplaced: "infra",
			},
			want: "prod-infra-webapp.packer.vars.json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := constructPackerComponentVarfileName(&tt.info)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConstructPackerComponentWorkingDir(t *testing.T) {
	t.Parallel()

	// Test basic working dir with folder prefix.
	atmosConfig1 := schema.AtmosConfiguration{
		BasePath: "base",
		Components: schema.Components{
			Packer: schema.Packer{
				BasePath: "packer",
			},
		},
	}
	info1 := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "infra",
		FinalComponent:        "app",
	}
	got1 := constructPackerComponentWorkingDir(&atmosConfig1, &info1)
	assert.Equal(t, filepath.Join("base", "packer", "infra", "app"), got1)

	// Test empty folder prefix.
	atmosConfig2 := schema.AtmosConfiguration{
		BasePath: "root",
		Components: schema.Components{
			Packer: schema.Packer{
				BasePath: "packer-templates",
			},
		},
	}
	info2 := schema.ConfigAndStacksInfo{
		ComponentFolderPrefix: "",
		FinalComponent:        "base",
	}
	got2 := constructPackerComponentWorkingDir(&atmosConfig2, &info2)
	assert.Equal(t, filepath.Join("root", "packer-templates", "base"), got2)
}

// TestConstructTerraformComponentVarfilePath_WithWorkdirPath tests varfile path with JIT vendored components.
// This test verifies that varfile paths correctly use workdir paths set by JIT provisioning.

// TestConstructTerraformComponentWorkingDir_JITVendoredComponent tests working dir for JIT vendored components.
// This simulates the scenario where a component is downloaded via JIT provisioning
// and the workdir path is set by the source provisioner.

func TestConstructPackerComponentVarfilePath(t *testing.T) {
	t.Parallel()

	// Test complete path construction.
	atmosConfig1 := schema.AtmosConfiguration{
		BasePath: "base",
		Components: schema.Components{
			Packer: schema.Packer{
				BasePath: "packer",
			},
		},
	}
	info1 := schema.ConfigAndStacksInfo{
		ContextPrefix:         "dev",
		ComponentFolderPrefix: "infra",
		Component:             "app",
		FinalComponent:        "app",
	}
	got1 := constructPackerComponentVarfilePath(&atmosConfig1, &info1)
	assert.Equal(t, filepath.Join("base", "packer", "infra", "app", "dev-app.packer.vars.json"), got1)

	// Test path with replaced folder prefix.
	atmosConfig2 := schema.AtmosConfiguration{
		BasePath: "root",
		Components: schema.Components{
			Packer: schema.Packer{
				BasePath: "packer-templates",
			},
		},
	}
	info2 := schema.ConfigAndStacksInfo{
		ContextPrefix:                 "prod",
		ComponentFolderPrefix:         "platform",
		ComponentFolderPrefixReplaced: "plat",
		Component:                     "base",
		FinalComponent:                "base",
	}
	got2 := constructPackerComponentVarfilePath(&atmosConfig2, &info2)
	assert.Equal(t, filepath.Join("root", "packer-templates", "platform", "base", "prod-plat-base.packer.vars.json"), got2)
}

func TestConstructHelmfileComponentVarfileName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info schema.ConfigAndStacksInfo
		want string
	}{
		{
			name: "simple component",
			info: schema.ConfigAndStacksInfo{
				ContextPrefix: "tenant1-ue2-dev",
				Component:     "echo-server",
			},
			want: "tenant1-ue2-dev-echo-server.helmfile.vars.yaml",
		},
		{
			name: "with folder prefix replaced",
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:                 "tenant1-ue2-prod",
				Component:                     "nginx",
				ComponentFolderPrefixReplaced: "apps",
			},
			want: "tenant1-ue2-prod-apps-nginx.helmfile.vars.yaml",
		},
		{
			name: "empty folder prefix replaced",
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:                 "dev-ue2-staging",
				Component:                     "monitoring",
				ComponentFolderPrefixReplaced: "",
			},
			want: "dev-ue2-staging-monitoring.helmfile.vars.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := constructHelmfileComponentVarfileName(&tt.info)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConstructHelmfileComponentVarfilePath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		atmosConfig schema.AtmosConfiguration
		info        schema.ConfigAndStacksInfo
		want        string
	}{
		{
			name: "basic path",
			atmosConfig: schema.AtmosConfiguration{
				BasePath: "project",
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						BasePath: filepath.Join("components", "helmfile"),
					},
				},
			},
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:         "tenant1-ue2-dev",
				ComponentFolderPrefix: "",
				Component:             "echo-server",
				FinalComponent:        "echo-server",
			},
			want: filepath.Join("project", "components", "helmfile", "echo-server", "tenant1-ue2-dev-echo-server.helmfile.vars.yaml"),
		},
		{
			name: "with folder prefix",
			atmosConfig: schema.AtmosConfiguration{
				BasePath: "base",
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						BasePath: "helmfile",
					},
				},
			},
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:         "prod-us-west-2",
				ComponentFolderPrefix: "apps",
				Component:             "api-gateway",
				FinalComponent:        "api-gateway",
			},
			want: filepath.Join("base", "helmfile", "apps", "api-gateway", "prod-us-west-2-api-gateway.helmfile.vars.yaml"),
		},
		{
			name: "with workdir path (JIT vendored)",
			atmosConfig: schema.AtmosConfiguration{
				BasePath: "project",
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						BasePath: filepath.Join("components", "helmfile"),
					},
				},
			},
			info: schema.ConfigAndStacksInfo{
				ContextPrefix:         "tenant1-ue2-dev",
				ComponentFolderPrefix: "",
				Component:             "vendored-chart",
				FinalComponent:        "vendored-chart",
				ComponentSection: map[string]any{
					provWorkdir.WorkdirPathKey: filepath.Join("tmp", "vendor", "chart"),
				},
			},
			want: filepath.Join("tmp", "vendor", "chart", "tenant1-ue2-dev-vendored-chart.helmfile.vars.yaml"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := constructHelmfileComponentVarfilePath(&tt.atmosConfig, &tt.info)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConstructHelmfileComponentWorkingDir_WithFolderPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		atmosConfig schema.AtmosConfiguration
		info        schema.ConfigAndStacksInfo
		want        string
	}{
		{
			name: "with folder prefix",
			atmosConfig: schema.AtmosConfiguration{
				BasePath: "base",
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						BasePath: filepath.Join("components", "helmfile"),
					},
				},
			},
			info: schema.ConfigAndStacksInfo{
				ComponentFolderPrefix: "apps",
				FinalComponent:        "nginx",
			},
			want: filepath.Join("base", "components", "helmfile", "apps", "nginx"),
		},
		{
			name: "deeply nested folder prefix",
			atmosConfig: schema.AtmosConfiguration{
				BasePath: "project",
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						BasePath: "helmfile",
					},
				},
			},
			info: schema.ConfigAndStacksInfo{
				ComponentFolderPrefix: filepath.Join("platform", "monitoring"),
				FinalComponent:        "prometheus",
			},
			want: filepath.Join("project", "helmfile", "platform", "monitoring", "prometheus"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := constructHelmfileComponentWorkingDir(&tt.atmosConfig, &tt.info)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestConstructNativeComponentWorkingDir verifies the component directory reported for
// native Kubernetes and Helm components, including the provisioner workdir override.
func TestConstructNativeComponentWorkingDir(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	atmosConfig := schema.AtmosConfiguration{
		BasePath: base,
		Components: schema.Components{
			Kubernetes: schema.Kubernetes{BasePath: filepath.Join("components", "kubernetes")},
			Helm:       schema.Helm{BasePath: filepath.Join("components", "helm")},
		},
	}
	info := schema.ConfigAndStacksInfo{FinalComponent: "app", ComponentFolderPrefix: "team", ComponentSection: map[string]any{}}

	assert.Equal(t, filepath.Join(base, "components", "kubernetes", "team", "app"),
		constructNativeComponentWorkingDir(&atmosConfig, &info, "kubernetes"))
	assert.Equal(t, filepath.Join(base, "components", "helm", "team", "app"),
		constructNativeComponentWorkingDir(&atmosConfig, &info, "helm"))

	workdirPath := filepath.Join("workdir", "kubernetes", "dev-app")
	info.ComponentSection[provWorkdir.WorkdirPathKey] = workdirPath
	assert.Equal(t, workdirPath, constructNativeComponentWorkingDir(&atmosConfig, &info, "kubernetes"))

	assert.Empty(t, constructNativeComponentWorkingDir(&atmosConfig, &schema.ConfigAndStacksInfo{FinalComponent: "app"}, "unknown"))
}

// TestDescribeComponentReportsNativeComponentPath verifies that describe component
// reports component_info.component_path for native Kubernetes and Helm components.
func TestDescribeComponentReportsNativeComponentPath(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(`base_path: .
components:
  kubernetes:
    base_path: components/kubernetes
  helm:
    base_path: components/helm
stacks:
  base_path: stacks
  included_paths: ['*.yaml']
  name_template: '{{ .vars.stage }}'
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stacks", "dev.yaml"), []byte(`vars: {stage: dev}
components:
  kubernetes:
    app:
      provider: kubectl
  helm:
    release:
      chart: ./chart
`), 0o600))
	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_BASE_PATH", root)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	for componentType, component := range map[string]string{"kubernetes": "app", "helm": "release"} {
		section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig: &atmosConfig, Component: component, Stack: "dev", ComponentType: componentType,
		})
		require.NoError(t, err, componentType)
		info, ok := section["component_info"].(map[string]any)
		require.True(t, ok, componentType)
		path, ok := info["component_path"].(string)
		require.True(t, ok, "component_info.component_path missing for %s", componentType)
		assert.True(t, strings.HasSuffix(filepath.ToSlash(path), "components/"+componentType+"/"+component), path)
	}
}
