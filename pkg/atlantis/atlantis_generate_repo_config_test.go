package atlantis_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

func TestAtlantisGenerateRepoConfig(t *testing.T) {
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = u.PrintAsYAML(&atmosConfig, atmosConfig)
	assert.Nil(t, err)

	atlantisConfig := atmosConfig.Integrations.Atlantis
	configTemplateName := "config-1"
	configTemplate := atlantisConfig.ConfigTemplates[configTemplateName]
	projectTemplateName := "project-1"
	projectTemplate := atlantisConfig.ProjectTemplates[projectTemplateName]
	workflowTemplateName := "workflow-1"
	workflowTemplate := atlantisConfig.ProjectTemplates[workflowTemplateName]
	projectTemplate.Workflow = workflowTemplateName

	atlantisYaml := schema.AtlantisConfigOutput{}
	atlantisYaml.Version = *configTemplate.Version
	atlantisYaml.Automerge = configTemplate.Automerge
	atlantisYaml.DeleteSourceBranchOnMerge = configTemplate.DeleteSourceBranchOnMerge
	atlantisYaml.ParallelPlan = configTemplate.ParallelPlan
	atlantisYaml.ParallelApply = configTemplate.ParallelApply
	atlantisYaml.Workflows = map[string]any{workflowTemplateName: workflowTemplate}
	atlantisYaml.AllowedRegexpPrefixes = configTemplate.AllowedRegexpPrefixes
	atlantisYaml.Projects = []schema.AtlantisProjectConfig{projectTemplate}

	err = u.PrintAsYAML(&atmosConfig, atlantisYaml)
	assert.Nil(t, err)
}

// This historical fixture also contains an extras manifest that contributes a
// differently configured vpc to tenant1-ue2-dev. Select the two unambiguous
// source manifests when exercising the per-stack template behavior.
const (
	devManifest     = "orgs/cp/tenant1/dev/us-east-2"
	stagingManifest = "orgs/cp/tenant1/staging/us-east-2"
)

func TestExecuteAtlantisGenerateRepoConfig(t *testing.T) {
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = e.ExecuteAtlantisGenerateRepoConfig(
		&atmosConfig,
		"/dev/stdout",
		"config-1",
		"project-1",
		[]string{devManifest, stagingManifest},
		nil,
	)

	assert.Nil(t, err)
}

func TestExecuteAtlantisGenerateRepoConfigStackOverrides(t *testing.T) {
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "atlantis.yaml")

	err = e.ExecuteAtlantisGenerateRepoConfig(&config, output, "config-1", "project-1", nil, nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
	// The dev and staging stacks request incompatible repository-wide settings.
	manifests := []string{devManifest, stagingManifest}
	err = e.ExecuteAtlantisGenerateRepoConfig(&config, output, "", "", manifests, nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	require.NoFileExists(t, output)
	require.NoError(t, e.ExecuteAtlantisGenerateRepoConfig(&config, output, "", "", []string{devManifest}, nil))
	read := func() schema.AtlantisConfigOutput {
		t.Helper()
		data, err := os.ReadFile(output)
		require.NoError(t, err)
		var result schema.AtlantisConfigOutput
		require.NoError(t, yaml.Unmarshal(data, &result))
		return result
	}
	scoped := read()
	require.Equal(t, []string{"dev/"}, scoped.AllowedRegexpPrefixes)
	require.NotEmpty(t, scoped.Projects)
	require.Contains(t, scoped.Workflows, "workflow-1")
	// Explicitly selecting the shared repo template keeps per-project overrides.
	require.NoError(t, e.ExecuteAtlantisGenerateRepoConfig(&config, output, "config-1", "", manifests, nil))
	all := read()
	require.Equal(t, config.Integrations.Atlantis.ConfigTemplates["config-1"].AllowedRegexpPrefixes, all.AllowedRegexpPrefixes)
	require.Greater(t, len(all.Projects), len(scoped.Projects))
}

func TestExecuteAtlantisGenerateRepoConfigAffectedOnly(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.CopyFS(repo, os.DirFS(filepath.Join("..", "..", "examples", "demo-atlantis"))))
	t.Chdir(repo)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", ".")

	// Keep the physical manifest path different from the logical stack name used by Atlantis.
	manifest := filepath.Join("stacks", "deploy", "first-slot.yaml")
	require.NoError(t, os.Rename(filepath.Join("stacks", "deploy", "demo.yaml"), manifest))
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	const remote = "https://example.invalid/atmos/affected-fixture.git"
	runGit(repo, "init", "--quiet")
	runGit(repo, "config", "user.name", "Atlantis Test")
	runGit(repo, "config", "user.email", "atlantis@example.invalid")
	runGit(repo, "config", "commit.gpgsign", "false")
	runGit(repo, "config", "core.hooksPath", t.TempDir())
	runGit(repo, "remote", "add", "origin", remote)
	runGit(repo, "add", "atmos.yaml", "stacks", "components")
	runGit(repo, "commit", "--quiet", "-m", "baseline")
	base := filepath.Join(t.TempDir(), "base")
	runGit(repo, "clone", "--quiet", "--no-local", repo, base)
	runGit(base, "remote", "set-url", "origin", remote)

	before, err := os.ReadFile(manifest)
	require.NoError(t, err)
	after := bytes.Replace(before, []byte("Hello from Atlantis"), []byte("Changed greeting"), 1)
	require.NotEqual(t, before, after)
	require.NoError(t, os.WriteFile(manifest, after, 0o600))
	runGit(repo, "add", manifest)
	runGit(repo, "commit", "--quiet", "-m", "change demo greeting")

	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "affected.yaml")
	require.NoError(t, e.ExecuteAtlantisGenerateRepoConfigAffectedOnly(&config, output, "", "", "", "", base, "", "", false, ""))
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	var result schema.AtlantisConfigOutput
	require.NoError(t, yaml.Unmarshal(data, &result))
	require.Len(t, result.Projects, 1)
	require.Equal(t, "demo-hello", result.Projects[0].Name)
	require.Len(t, result.Workflows, 1)
	require.Contains(t, result.Workflows, result.Projects[0].Workflow)
}
