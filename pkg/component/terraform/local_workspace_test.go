package terraform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestScopeLocalPlanWorkspace(t *testing.T) {
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	root := t.TempDir()
	config := &schema.AtmosConfiguration{}
	config.Components.Terraform.Init.Reconfigure = schema.TerraformInitReconfigureAuto
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	info := &schema.ConfigAndStacksInfo{SubCommand: "plan", TerraformWorkspace: "blue", ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "blue"}}
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
	require.False(t, hasScopedWorkspace(info))
	require.Equal(t, schema.TerraformInitReconfigureAuto, config.Components.Terraform.Init.Reconfigure)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", "blue"), 0o755))
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
	require.True(t, hasScopedWorkspace(info))
	require.True(t, shouldSkipWorkspaceSetup(info))
	info.ComponentEnvList = []string{"TF_WORKSPACE=other"}
	require.ErrorContains(t, scopeLocalWorkspace(t.Context(), config, info, root), "differs")
	info.ComponentEnvList = nil
	info.SubCommand = "workspace"
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
	require.False(t, hasScopedWorkspace(info))
	info.SubCommand = "plan"
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"s3\" {}\n}"), 0o600))
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
	require.False(t, hasScopedWorkspace(info))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {"), 0o600))
	require.Error(t, scopeLocalWorkspace(t.Context(), config, info, root))
	info.ComponentMetadataSection = nil
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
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
			require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
			require.Contains(t, info.ComponentEnvList, "TF_WORKSPACE=blue")
		})
	}
}

func TestLocalApplyScopesWorkspaceToProcess(t *testing.T) {
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	root := t.TempDir()
	marker := filepath.Join(root, ".terraform", "environment")
	require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0o700))
	require.NoError(t, os.WriteFile(marker, []byte("other"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", "blue"), 0o700))
	for _, command := range []string{subcommandApply, subcommandDeploy} {
		t.Run(command, func(t *testing.T) {
			config := &schema.AtmosConfiguration{}
			config.Stacks.IncludedPaths = []string{"*.yaml"}
			info := &schema.ConfigAndStacksInfo{
				SubCommand: command, TerraformWorkspace: "blue",
				ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "blue"},
			}
			require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
			require.Contains(t, info.ComponentEnvList, "TF_WORKSPACE=blue")
			require.True(t, shouldSkipWorkspaceSetup(info))
			data, err := os.ReadFile(marker)
			require.NoError(t, err)
			require.Equal(t, "other", string(data))
		})
	}
}

func TestStandalonePlanUsesNativeBackendCache(t *testing.T) {
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n backend \"local\" {}\n}\n"), 0o600))
	data := filepath.Join(root, ".terraform")
	require.NoError(t, os.Mkdir(data, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(data, "terraform.tfstate"), []byte(`{"backend":{"type":"local","config":{"path":null,"workspace_dir":null}}}`), 0o600))

	for _, tc := range []struct {
		name            string
		policy          schema.TerraformInitReconfigure
		generateBackend bool
		wantReconfigure bool
	}{
		{name: "first named plan"},
		{name: "explicit always", policy: schema.TerraformInitReconfigureAlways, wantReconfigure: true},
		{name: "Atmos-generated backend", generateBackend: true, wantReconfigure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := &schema.AtmosConfiguration{}
			config.Components.Terraform.InitRunReconfigure = true
			config.Components.Terraform.Init.Reconfigure = tc.policy
			config.Components.Terraform.AutoGenerateBackendFile = tc.generateBackend
			config.Stacks.IncludedPaths = []string{"*.yaml"}
			info := &schema.ConfigAndStacksInfo{
				SubCommand: "plan", TerraformWorkspace: "default",
				ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "default"},
			}
			require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
			in := newAutoInitInputs(config, info, root, "")
			decision := decideAutoInit(config, info, in, false)
			require.True(t, decision.RunInit)
			require.Equal(t, tc.wantReconfigure, decision.Reconfigure)
			recovery, err := classifyInitRecovery(config, info, "Backend configuration changed")
			if tc.wantReconfigure {
				require.NoError(t, err)
				require.True(t, recovery.WithReconfigure)
			} else {
				require.Error(t, err)
				require.False(t, recovery.Run)
			}
		})
	}
}

func TestScopeLocalPlanWorkspaceWrapper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX version probe")
	}
	root := t.TempDir()
	cmd := filepath.Join(root, "iac")
	require.NoError(t, os.WriteFile(cmd, []byte("#!/bin/sh\nprintf 'OpenTofu v1.10.0\\n'\n"), 0o700))
	for file, body := range map[string]string{
		"backend.tf":                   "terraform {\n backend \"s3\" {}\n}",
		"backend.tofu":                 "terraform {\n backend \"local\" {}\n}",
		".terraform/terraform.tfstate": `{"backend":{"type":"local","config":{}}}`,
	} {
		path := filepath.Join(root, file)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	t.Setenv("TF_DATA_DIR", "")
	t.Setenv("TF_WORKSPACE", "")
	config := &schema.AtmosConfiguration{}
	config.Stacks.IncludedPaths = []string{"*.yaml"}
	info := &schema.ConfigAndStacksInfo{Command: cmd, SubCommand: "plan", TerraformWorkspace: "default", ComponentMetadataSection: map[string]any{"component": "network", "terraform_workspace": "default"}}
	require.NoError(t, scopeLocalWorkspace(t.Context(), config, info, root))
	require.True(t, hasScopedWorkspace(info))
}
