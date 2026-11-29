package terraform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestScopeLocalPlanWorkspace(t *testing.T) {
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	root := t.TempDir()
	config := &schema.AtmosConfiguration{}
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	info := &schema.ConfigAndStacksInfo{SubCommand: "plan", TerraformWorkspace: "blue", ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "blue"}}
	require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
	require.False(t, hasScopedWorkspace(info))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", "blue"), 0o755))
	require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
	require.True(t, hasScopedWorkspace(info))
	require.True(t, shouldSkipWorkspaceSetup(info))
	info.ComponentEnvList = []string{"TF_WORKSPACE=other"}
	require.ErrorContains(t, scopeLocalPlanWorkspace(config, info, root), "differs")
	info.ComponentEnvList = nil
	info.SubCommand = "workspace"
	require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
	require.False(t, hasScopedWorkspace(info))
	info.SubCommand = "plan"
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"s3\" {}\n}"), 0o600))
	require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
	require.False(t, hasScopedWorkspace(info))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {"), 0o600))
	require.Error(t, scopeLocalPlanWorkspace(config, info, root))
	info.ComponentMetadataSection = nil
	require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
	require.False(t, hasScopedWorkspace(info))
}

func TestScopeLocalPlanWorkspaceUsesEffectiveDataDir(t *testing.T) {
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "process-cache")
	config := &schema.AtmosConfiguration{Env: map[string]string{"TF_DATA_DIR": "config-cache"}}
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"project config", nil, "config-cache"},
		{"component override", []string{"TF_DATA_DIR=component-cache"}, "component-cache"},
		{"explicit empty value", []string{"TF_DATA_DIR="}, ".terraform"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"process-cache", "config-cache", "component-cache", ".terraform"} {
				require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
				cache := `{"backend":{"type":"local","config":{"workspace_dir":"` + dir + `-workspaces"}}}`
				require.NoError(t, os.WriteFile(filepath.Join(root, dir, "terraform.tfstate"), []byte(cache), 0o600))
			}
			// Only the expected backend contains the named workspace.
			require.NoError(t, os.MkdirAll(filepath.Join(root, tc.want+"-workspaces", "blue"), 0o700))
			info := &schema.ConfigAndStacksInfo{SubCommand: "plan", TerraformWorkspace: "blue", ComponentEnvList: tc.env, ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "blue"}}
			require.NoError(t, scopeLocalPlanWorkspace(config, info, root))
			require.Contains(t, info.ComponentEnvList, "TF_WORKSPACE=blue")
		})
	}
}
