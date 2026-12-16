package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestRegistrationDetectsOwnerUsingInitializedComponentDataDir(t *testing.T) {
	for _, workspace := range []string{"default", "blue"} {
		t.Run(workspace, func(t *testing.T) {
			r := registration(t)
			r.Explicit, r.Workspace = terraform, workspace
			stacks := filepath.Join(r.Project, "stacks")
			write(t, filepath.Join(stacks, "dev.yaml"), `import: [catalog/terraform]
components:
  terraform:
    existing:
      metadata: {component: infra/net, terraform_workspace: `+workspace+`}
      env: {TF_DATA_DIR: selected-cache}
`)
			write(t, filepath.Join(stacks, "catalog", "terraform.yaml"), "terraform: {env: {TF_DATA_DIR: other-cache}}")
			write(t, filepath.Join(r.Dir, "selected-cache", "terraform.tfstate"), `{"backend":{"type":"local","config":{"path":"../../shared/state","workspace_dir":"../../shared/spaces"}}}`)
			write(t, filepath.Join(r.Dir, "other-cache", "terraform.tfstate"), "{")
			r.Dir = filepath.Join(r.Project, "new")
			write(t, filepath.Join(r.Dir, "main.tf"), "terraform {\n backend \"local\" {\n  path = \"../shared/state\"\n  workspace_dir = \"../shared/spaces\"\n }\n}")
			require.NoError(t, os.MkdirAll(filepath.Join(r.Project, "shared", "spaces", workspace), 0o700))
			r.Stack = "prod"
			err := r.Save(t.Context())
			require.ErrorContains(t, err, "component existing in Atmos stack dev")
			require.ErrorContains(t, err, "--share-state")
			require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
			r.ShareState = true
			require.NoError(t, r.Save(t.Context()))
		})
	}
}

func TestRegisteredStateDataDirPrecedence(t *testing.T) {
	r := registration(t)
	stacks := filepath.Join(r.Project, "stacks")
	config := &schema.AtmosConfiguration{Env: map[string]string{"TF_DATA_DIR": "config-cache"}}
	file := filepath.Join(stacks, "dev.yaml")
	const owner = "components:\n  terraform:\n    net:\n      metadata: {component: infra/net, terraform_workspace: default}\n"
	const scoped = "terraform: {env: {TF_DATA_DIR: terraform-cache}}\n"
	absolute := t.TempDir()
	t.Setenv("TF_DATA_DIR", absolute)
	for _, dir := range []string{".terraform", "config-cache", "global-cache", "terraform-cache", "component-cache", "overrides-cache", absolute} {
		cache := dir
		if !filepath.IsAbs(cache) {
			cache = filepath.Join(r.Dir, cache)
		}
		write(t, filepath.Join(cache, "terraform.tfstate"), fmt.Sprintf(`{"backend":{"type":"local","config":{"path":%q}}}`, filepath.Base(dir)+".tfstate"))
	}
	write(t, filepath.Join(stacks, "catalog", "common.yaml"), scoped)
	for _, tc := range []struct {
		name, manifest, want string
		config               *schema.AtmosConfiguration
	}{
		{"process absolute", owner, filepath.Base(absolute), nil},
		{"project config", owner, "config-cache", config},
		{"stack env", "env: {TF_DATA_DIR: global-cache}\n" + owner, "global-cache", config},
		{"inherited terraform env wins over local stack env", "import: [catalog/common]\nenv: {TF_DATA_DIR: global-cache}\n" + owner, "terraform-cache", config},
		{"stack overrides win over explicit environment", "overrides: {env: {TF_DATA_DIR: overrides-cache}}\n" + owner + "      env: {TF_DATA_DIR: component-cache}\n", "overrides-cache", config},
		{"terraform overrides win over stack overrides", "overrides: {env: {TF_DATA_DIR: global-cache}}\nterraform: {overrides: {env: {TF_DATA_DIR: terraform-cache}}}\n" + owner, "terraform-cache", config},
		{"component env", scoped + owner + "      env: {TF_DATA_DIR: component-cache}\n", "component-cache", config},
		{"component overrides", owner + "      env: {TF_DATA_DIR: !env NEVER_READ}\n      overrides: {env: {TF_DATA_DIR: overrides-cache}}\n", "overrides-cache", config},
		{"unrelated stack overrides preserve component overrides", "overrides: {vars: {stage: dev}}\n" + owner + "      overrides: {env: {TF_DATA_DIR: overrides-cache}}\n", "overrides-cache", config},
		{"stack overrides replace component overrides", "overrides: {env: {TF_DATA_DIR: global-cache}}\n" + owner + "      overrides: {env: {TF_DATA_DIR: overrides-cache}}\n", "global-cache", config},
		{"empty component value clears ambient", scoped + owner + "      env: {TF_DATA_DIR: ''}\n", ".terraform", config},
		{"unset component key", scoped + owner + "      env: {TF_DATA_DIR: !unset ''}\n", "config-cache", config},
		{"unset env section", scoped + owner + "      env: !unset\n", filepath.Base(absolute), nil},
		{"alias", owner + "      vars: {cache: &cache component-cache}\n      env: {TF_DATA_DIR: *cache}\n", "component-cache", config},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, file, tc.manifest)
			owners := map[string]string{}
			require.NoError(t, indexManifestStates(file, r.Project, tc.config, owners))
			root, err := filepath.EvalSymlinks(r.Dir)
			require.NoError(t, err)
			require.Equal(t, map[string]string{filepath.Join(root, tc.want+".tfstate"): "component net in Atmos stack dev (workspace default)"}, owners)
		})
	}
}

func TestNewRegistrationUsesEffectiveDataDir(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	r.Config = &schema.AtmosConfiguration{Env: map[string]string{"TF_DATA_DIR": "configured"}}
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.StacksBaseAbsolutePath = filepath.Join(r.Project, "stacks")
	r.Config.TerraformDirAbsolutePath = r.Project
	write(t, filepath.Join(r.Project, "atmos.yaml"), "# existing project")
	write(t, filepath.Join(r.Dir, "ambient", "terraform.tfstate"), "{")
	t.Setenv("TF_DATA_DIR", "ambient")
	cache := filepath.Join(r.Dir, "configured", "terraform.tfstate")
	write(t, cache, `{"backend":{"type":"local","config":{"path":"custom"}}}`)
	file := filepath.Join(r.Config.StacksBaseAbsolutePath, "dev.yaml")
	require.ErrorContains(t, r.Save(t.Context()), "cached backend path differs")
	require.NoFileExists(t, file)
	write(t, cache, `{"backend":{"type":"local","config":{"path":"terraform.tfstate"}}}`)
	write(t, filepath.Join(r.Dir, "configured", "environment"), "blue")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o700))
	require.NoError(t, r.Save(t.Context()))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(data), "terraform_workspace: blue")
	// A previously registered component can override its project's environment on retry.
	write(t, file, string(data)+"      env: {TF_DATA_DIR: ''}\n")
	write(t, cache, "{")
	require.NoError(t, r.Save(t.Context()))
}

func TestRegistrationRejectsUnknownStateDataDir(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Stack = terraform, "prod"
	stacks := filepath.Join(r.Project, "stacks")
	for _, env := range []string{"{TF_DATA_DIR: !env UNREAD}", "{TF_DATA_DIR: '{{ .vars.cache }}'}", "{TF_DATA_DIR: [a, b]}", "!include environment.yaml"} {
		write(t, filepath.Join(stacks, "dev.yaml"), "components:\n  terraform:\n    net:\n      metadata: {component: infra/net, terraform_workspace: default}\n      env: "+env+"\n")
		err := r.Save(t.Context())
		require.ErrorContains(t, err, "cannot determine the effective TF_DATA_DIR")
		require.ErrorContains(t, err, "component net in Atmos stack dev")
		require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
	}
}

func TestAmbiguousImportOverridesCannotHideOwner(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Stack = terraform, "prod"
	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "catalog", "override.yaml"), "overrides: {env: {TF_DATA_DIR: cache}}")
	write(t, filepath.Join(stacks, "dev.yaml"), "import: [catalog/override]\ncomponents: {terraform: {net: {metadata: {component: infra/net, terraform_workspace: default}}}}")
	require.ErrorContains(t, r.Save(t.Context()), "cannot determine the effective TF_DATA_DIR")
	require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
}

func TestDataDirKeyOnWindows(t *testing.T) {
	key, uncertain := envKey(map[string]int{"tf_data_dir": 1}, "windows", "TF_DATA_DIR")
	require.Equal(t, "tf_data_dir", key)
	require.False(t, uncertain)
	_, uncertain = envKey(map[string]int{"TF_DATA_DIR": 1, "Tf_Data_Dir": 2}, "windows", "TF_DATA_DIR")
	require.True(t, uncertain)
	key, uncertain = envKey(map[string]int{"OTHER": 1}, "windows", "TF_DATA_DIR")
	require.Equal(t, "TF_DATA_DIR", key)
	require.False(t, uncertain)
}

func TestDataDirRejectsUnresolvedInheritedEnvironment(t *testing.T) {
	r := registration(t)
	file := filepath.Join(r.Project, "stacks", "dev.yaml")
	const component = "components:\n  terraform:\n    net:\n      metadata: {component: infra/net, terraform_workspace: default}\n"
	for _, manifest := range []string{
		component + "      component: inherited\n",
		"terraform: !include metadata.yaml\n" + component,
	} {
		write(t, file, manifest)
		require.ErrorContains(t, indexManifestStates(file, r.Project, nil, map[string]string{}), "cannot determine the effective TF_DATA_DIR")
	}
	config := &schema.AtmosConfiguration{}
	config.Templates.Settings.Delimiters = []string{"<<", ">>"}
	write(t, file, component+"      env: {TF_DATA_DIR: '<< .vars.cache >>'}\n")
	require.ErrorContains(t, indexManifestStates(file, r.Project, config, map[string]string{}), "cannot determine the effective TF_DATA_DIR")
	config.Templates.Settings.Delimiters = []string{"<<"}
	require.ErrorContains(t, indexManifestStates(file, r.Project, config, map[string]string{}), "delimiters")
}

func TestRegistrationDetectsWorkspaceEnvOwner(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Workspace, r.Stack = terraform, "blue", "prod"
	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "dev.yaml"), "import: [catalog/base]")
	write(t, filepath.Join(stacks, "catalog", "base.yaml"), "components: {terraform: {existing: {metadata: {component: infra/net, terraform_workspace: default}, env: {TF_WORKSPACE: blue}}}}")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o700))
	err := r.Save(t.Context())
	require.ErrorContains(t, err, "component existing in Atmos stack dev (workspace blue)")
	require.ErrorContains(t, err, "--share-state")
	require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
}

func TestInheritedOwnerWorkspacePrecedence(t *testing.T) {
	t.Setenv(workspaceEnv, "ambient")
	for _, tc := range []struct {
		name      string
		project   map[string]string
		component envSetting
		want      []string
	}{
		{"process", nil, envSetting{}, []string{"metadata", "ambient"}},
		{"project", map[string]string{workspaceEnv: "project"}, envSetting{}, []string{"project"}},
		{"component", map[string]string{workspaceEnv: "project"}, envSetting{value: "component", tag: "!!str"}, []string{"component"}},
		{"cleared", nil, envSetting{tag: "!!str"}, []string{"metadata"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ownerWorkspaces(&schema.AtmosConfiguration{Env: tc.project}, tc.component, "metadata")
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestAmbientWorkspacePreservesRecordedOwner(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Stack = terraform, "prod"
	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "dev.yaml"), "components: {terraform: {existing: {metadata: {component: infra/net, terraform_workspace: default}}}}")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o700))
	for _, tc := range []struct{ name, ambient, requested string }{
		{"ambient target", "blue", "blue"},
		{"recorded target while overridden", "blue", "default"},
		{"recorded target after clearing environment", "", "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(workspaceEnv, tc.ambient)
			r.Workspace = tc.requested
			file := filepath.Join(stacks, "prod.yaml")
			t.Cleanup(func() { _ = os.Remove(file) })
			err := r.Save(t.Context())
			if err == nil {
				t.Setenv(workspaceEnv, "")
				data, readErr := os.ReadFile(file)
				require.NoError(t, readErr)
				t.Fatalf("unexpected registration after clearing TF_WORKSPACE: %s", data)
			}
			require.ErrorContains(t, err, "component existing in Atmos stack dev (workspace "+tc.requested+")")
			require.NoFileExists(t, file)
		})
	}
}
