package atlantis

import (
	"os"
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
	"github.com/cloudposse/atmos/tests"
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
	atlantisYaml.Version = configTemplate.Version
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
	// Check for Git repository with valid remotes precondition
	tests.RequireGitRemoteWithValidURL(t)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	// We are using `atmos.yaml` from this dir. This `atmos.yaml` has set base_path: "../../tests/fixtures/scenarios/complete",
	// which will be wrong for the remote repo which is cloned into a temp dir.
	// Set the correct base path for the cloned remote repo
	atmosConfig.BasePath = "./tests/fixtures/scenarios/complete"

	err = e.ExecuteAtlantisGenerateRepoConfigAffectedOnly(
		&atmosConfig,
		"/dev/stdout",
		"",
		"",
		"",
		"",
		"../..",
		"",
		"",
		false,
		"",
	)

	assert.Nil(t, err)
}
