package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/atlantis"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestExecuteAtlantisGenerateRepoConfigWithStackNameTemplate(t *testing.T) {
	stacksPath := "../tests/fixtures/scenarios/atlantis-generate-repo-config"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = executeAtlantisGenerateRepoConfig(
		&atmosConfig,
		"/dev/stdout",
		&atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1", ProjectTemplate: "project-1"}},
	)

	assert.Nil(t, err)
}

func TestAtlantisAffectedComparedWithCheckout(t *testing.T) {
	NewTestKit(t)
	// Compare a standalone repository with itself, including in worktree checkouts.
	repo := t.TempDir()
	const fixture = "tests/fixtures/scenarios/atlantis-generate-repo-config"
	stacksPath := filepath.Join(repo, fixture)
	require.NoError(t, os.CopyFS(stacksPath, os.DirFS(filepath.Join("..", fixture))))
	initAtlantisGitFixture(t, repo)
	atlantisGit(t, repo, "add", ".")
	atlantisGit(t, repo, "commit", "--quiet", "-m", "stack fixture")
	t.Chdir(repo)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	output := filepath.Join(t.TempDir(), "atlantis.yaml")
	stderr := captureUIStderr(t, func() {
		err = executeAtlantisGenerateRepoConfigAffectedOnly(
			output, &atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1", ProjectTemplate: "project-1"}},
			&e.DescribeAffectedCmdArgs{CLIConfig: &atmosConfig, RepoPath: repo, ProcessTemplates: true, ProcessYamlFunctions: true},
		)
	})
	require.NoError(t, err)
	require.Contains(t, stderr, "Generated "+output+" with 0 projects.")
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	var result schema.AtlantisConfigOutput
	require.NoError(t, yaml.Unmarshal(data, &result))
	require.Empty(t, result.Projects)
}

func TestAtlantisAffectedComparisonRejectsConflictingTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atlantis.yaml")
	err := executeAtlantisGenerateRepoConfigAffectedOnly(
		path, &atlantis.Options{}, &e.DescribeAffectedCmdArgs{CLIConfig: &schema.AtmosConfiguration{}, Ref: "refs/heads/main", RepoPath: "."},
	)
	require.ErrorIs(t, err, errUtils.ErrAtlantisInvalidFlags)
	require.ErrorContains(t, err, "--repo-path")
	require.NoFileExists(t, path)
}

func TestAtlantisOptionsRejectIncompleteSelectorRegistration(t *testing.T) {
	// A caller with a missing or wrongly typed selector flag must fail before
	// generating an unrestricted repository configuration.
	fields := []string{"config-template", "project-template", "stacks", "components", "tags", "labels"}
	for _, name := range fields {
		t.Run(name, func(t *testing.T) {
			flags := pflag.NewFlagSet("repo-config", pflag.ContinueOnError)
			for _, field := range fields {
				if field == name {
					continue
				}
				switch field {
				case "tags":
					flags.StringSlice(field, nil, "")
				case "labels":
					flags.StringArray(field, nil, "")
				default:
					flags.String(field, "", "")
				}
			}
			opts, err := atlantisOptionsFromFlags(flags)
			require.ErrorContains(t, err, name)
			require.Nil(t, opts)
		})
	}
}

func TestAtlantisOutputPreservedOnError(t *testing.T) {
	fixture, err := filepath.Abs("../tests/fixtures/scenarios/atlantis-generate-repo-config")
	require.NoError(t, err)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", fixture)
	t.Setenv("ATMOS_BASE_PATH", fixture)
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "atlantis.yaml")
	require.NoError(t, os.WriteFile(output, []byte("previous config"), 0o600))
	err = executeAtlantisGenerateRepoConfig(&config, output, &atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "nonexistent"}})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	require.Equal(t, "previous config", string(data))
	err = executeAtlantisGenerateRepoConfig(&config, filepath.Join(output, "subdir", "atlantis.yaml"), &atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1", ProjectTemplate: "project-1"}})
	require.Error(t, err)
}

// This historical fixture also contains an extras manifest that contributes a
// differently configured vpc to tenant1-ue2-dev. Select the two unambiguous
// source manifests when exercising the per-stack template behavior.
const (
	devManifest     = "orgs/cp/tenant1/dev/us-east-2"
	stagingManifest = "orgs/cp/tenant1/staging/us-east-2"
)

func TestExecuteAtlantisGenerateRepoConfig(t *testing.T) {
	t.Chdir("../pkg/atlantis")
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	err = executeAtlantisGenerateRepoConfig(
		&atmosConfig,
		"/dev/stdout",
		&atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1", ProjectTemplate: "project-1"}, Stacks: []string{devManifest, stagingManifest}},
	)

	assert.Nil(t, err)
}

func TestExecuteAtlantisGenerateRepoConfigStackOverrides(t *testing.T) {
	t.Chdir("../pkg/atlantis")
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "atlantis.yaml")

	err = executeAtlantisGenerateRepoConfig(&config, output, &atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1", ProjectTemplate: "project-1"}})
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
	// The dev and staging stacks request incompatible repository-wide settings.
	manifests := []string{devManifest, stagingManifest}
	err = executeAtlantisGenerateRepoConfig(&config, output, &atlantis.Options{Stacks: manifests})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	require.NoFileExists(t, output)
	require.NoError(t, executeAtlantisGenerateRepoConfig(&config, output, &atlantis.Options{Stacks: []string{devManifest}}))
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
	require.NoError(t, executeAtlantisGenerateRepoConfig(&config, output, &atlantis.Options{Templates: atlantis.TemplateOptions{ConfigTemplate: "config-1"}, Stacks: manifests}))
	all := read()
	require.Equal(t, config.Integrations.Atlantis.ConfigTemplates["config-1"].AllowedRegexpPrefixes, all.AllowedRegexpPrefixes)
	require.Greater(t, len(all.Projects), len(scoped.Projects))
}

func TestExecuteAtlantisGenerateRepoConfigAffectedOnly(t *testing.T) {
	repo := t.TempDir()
	require.NoError(t, os.CopyFS(repo, os.DirFS(filepath.Join("..", "examples", "demo-atlantis"))))
	t.Chdir(repo)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", ".")

	// Keep the physical manifest path different from the logical stack name used by Atlantis.
	manifest := filepath.Join("stacks", "deploy", "first-slot.yaml")
	require.NoError(t, os.Rename(filepath.Join("stacks", "deploy", "demo.yaml"), manifest))
	initAtlantisGitFixture(t, repo)
	atlantisGit(t, repo, "add", "atmos.yaml", "stacks", "components")
	atlantisGit(t, repo, "commit", "--quiet", "-m", "baseline")
	base := filepath.Join(t.TempDir(), "base")
	atlantisGit(t, repo, "clone", "--quiet", "--no-local", repo, base)
	atlantisGit(t, base, "remote", "set-url", "origin", atlantisFixtureRemote)

	before, err := os.ReadFile(manifest)
	require.NoError(t, err)
	after := bytes.Replace(before, []byte("Hello from Atlantis"), []byte("Changed greeting"), 1)
	require.NotEqual(t, before, after)
	require.NoError(t, os.WriteFile(manifest, after, 0o600))
	atlantisGit(t, repo, "add", manifest)
	atlantisGit(t, repo, "commit", "--quiet", "-m", "change demo greeting")

	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "affected.yaml")
	require.NoError(t, executeAtlantisGenerateRepoConfigAffectedOnly(output, &atlantis.Options{}, &e.DescribeAffectedCmdArgs{CLIConfig: &config, RepoPath: base, ProcessTemplates: true, ProcessYamlFunctions: true}))
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	var result schema.AtlantisConfigOutput
	require.NoError(t, yaml.Unmarshal(data, &result))
	require.Len(t, result.Projects, 1)
	require.Equal(t, "demo-hello", result.Projects[0].Name)
	require.Len(t, result.Workflows, 1)
	require.Contains(t, result.Workflows, result.Projects[0].Workflow)
}

func TestAtlantisInvalidNaming(t *testing.T) {
	root := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathConfigDir: root, TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform"), StacksBaseAbsolutePath: filepath.Join(root, "stacks")}
	component := map[string]any{"metadata": map[string]any{"terraform_workspace_template": "{{ invalidWorkspaceHelper }}"}}
	stacks := map[string]any{"dev": map[string]any{"components": map[string]any{"terraform": map[string]any{"app": component}}}}
	_, err := atlantis.Generate(config, "", &atlantis.Options{}, stacks, e.NamingResolver())
	require.ErrorContains(t, err, "invalidWorkspaceHelper")

	delete(component, "metadata")
	config.Stacks.NameTemplate = "{{ invalidStackHelper }}"
	_, err = atlantis.Generate(config, "", &atlantis.Options{}, stacks, e.NamingResolver())
	require.ErrorContains(t, err, "invalidStackHelper")
}

// TestProcessStacksPropagatesAtlantisProjectNameBuildError verifies that
// ProcessStacks surfaces an error when the integration
// fails to decode `settings.atlantis.project_template` (a string where a bool
// field is expected), instead of silently ignoring it.
func TestProcessStacksPropagatesAtlantisProjectNameBuildError(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	atmosYAML := `
base_path: "./"
stacks:
  base_path: stacks
  included_paths:
    - "**/*"
components:
  terraform:
    base_path: components/terraform
`
	stackYAML := `
vars:
  stage: dev
components:
  terraform:
    mock:
      settings:
        atlantis:
          project_template:
            name: "mock-project"
            delete_source_branch_on_merge: "not-a-bool"
      vars:
        stage: dev
`
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(atmosYAML), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join("components", "terraform", "mock"), 0o755))
	require.NoError(t, os.MkdirAll("stacks", 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("stacks", "dev.yaml"), []byte(stackYAML), 0o644))

	info := schema.ConfigAndStacksInfo{
		ComponentFromArg: "mock",
		Stack:            "dev",
		ComponentType:    cfg.TerraformComponentType,
	}
	atmosConfig, err := cfg.InitCliConfig(info, true)
	require.NoError(t, err)

	e.ClearFindStacksMapCache()
	t.Cleanup(e.ClearFindStacksMapCache)

	_, err = e.ProcessStacks(&atmosConfig, info, true, true, false, nil, nil)
	require.ErrorContains(t, err, "delete_source_branch_on_merge")
}

const atlantisFixtureRemote = "https://example.invalid/atmos/affected-fixture.git"

func initAtlantisGitFixture(t *testing.T, repo string) {
	t.Helper()
	atlantisGit(t, repo, "init", "--quiet")
	atlantisGit(t, repo, "config", "user.name", "Atlantis Test")
	atlantisGit(t, repo, "config", "user.email", "atlantis@example.invalid")
	atlantisGit(t, repo, "config", "commit.gpgsign", "false")
	atlantisGit(t, repo, "config", "core.hooksPath", t.TempDir())
	atlantisGit(t, repo, "remote", "add", "origin", atlantisFixtureRemote)
}

func atlantisGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
}
