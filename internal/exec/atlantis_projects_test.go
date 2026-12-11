package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func atlantisStack(name string, components map[string]any) map[string]any {
	return map[string]any{"name": name, "components": map[string]any{"terraform": components}}
}

func atlantisTestConfig(t *testing.T) *schema.AtmosConfiguration {
	t.Helper()
	root := t.TempDir()
	return &schema.AtmosConfiguration{
		BasePathConfigDir:        root,
		TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform"),
		StacksBaseAbsolutePath:   filepath.Join(root, "stacks"),
	}
}

func TestAtlantisDiscovery(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{
		"a": atlantisStack("dev", map[string]any{
			"app":      map[string]any{},
			"abstract": map[string]any{"metadata": map[string]any{"type": "abstract"}},
			"off":      map[string]any{"metadata": map[string]any{"enabled": false}},
			"bad":      42,
		}),
		"b": atlantisStack("qa", map[string]any{"app": map[string]any{}}),
	}
	for _, selector := range []string{"a", "dev"} {
		out, err := generateAtlantisProjects(config, "", &atlantisGenerationOptions{stacks: []string{selector}}, stacks)
		require.NoError(t, err)
		require.Len(t, out.Projects, 1)
		assert.Equal(t, "dev-app", out.Projects[0].Name)
	}
	out, err := generateAtlantisProjects(config, "", &atlantisGenerationOptions{components: []string{"absent"}}, stacks)
	require.NoError(t, err)
	assert.Empty(t, out.Projects)
	assert.Equal(t, "disabled", out.Autodiscover.Mode)
}

func TestAtlantisConflictingDeploymentAcrossFiles(t *testing.T) {
	stacks := map[string]any{"a": atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"value": "first"}}}), "b": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	_, err := generateAtlantisProjects(atlantisTestConfig(t), "", &atlantisGenerationOptions{}, stacks)
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
}

func TestAtlantisAffectedLogicalNameCollidesWithFilename(t *testing.T) {
	stacks := map[string]any{"qa": atlantisStack("dev", map[string]any{"app": map[string]any{}}), "orgs/b": atlantisStack("qa", map[string]any{"app": map[string]any{}})}
	opts := &atlantisGenerationOptions{affectedProjects: map[[2]string]bool{{"qa", "app"}: true}}
	output, err := generateAtlantisProjects(atlantisTestConfig(t), "", opts, stacks)
	require.NoError(t, err)
	require.Len(t, output.Projects, 1)
	assert.Equal(t, "qa-app", output.Projects[0].Name)
}

func TestAtlantisSelectorScope(t *testing.T) {
	config := atlantisTestConfig(t)

	app := func(value string) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{"managed": value}}, "vars": map[string]any{"managed": "yes"}}
	}
	stacks := map[string]any{
		"dev": atlantisStack("", map[string]any{"app": app("{{ .vars.managed }}"), "skip": app("no")}),
		"qa":  atlantisStack("", map[string]any{"app": app("!env managed")}),
	}
	opts := atlantisGenerationOptions{selectors: AffectedFilter{Labels: map[string]string{"managed": "yes"}}, stacks: []string{"dev"}}
	out, err := generateAtlantisProjects(config, "", &opts, stacks)
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.Equal(t, "dev-app", out.Projects[0].Name)
	opts.stacks = nil
	_, err = generateAtlantisProjects(config, "", &opts, stacks)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestAtlantisInvalidNaming(t *testing.T) {
	config := atlantisTestConfig(t)
	component := map[string]any{"metadata": map[string]any{"terraform_workspace_template": "{{ invalidWorkspaceHelper }}"}}
	stacks := map[string]any{"dev": atlantisStack("", map[string]any{"app": component})}
	_, err := generateAtlantisProjects(config, "", &atlantisGenerationOptions{}, stacks)
	require.ErrorContains(t, err, "invalidWorkspaceHelper")

	stacks["dev"] = atlantisStack("", map[string]any{"app": map[string]any{}})
	config.Stacks.NameTemplate = "{{ invalidStackHelper }}"
	_, err = generateAtlantisProjects(config, "", &atlantisGenerationOptions{}, stacks)
	require.ErrorContains(t, err, "invalidStackHelper")
}

func TestAtlantisIdenticalDeploymentAcrossFiles(t *testing.T) {
	component := map[string]any{"app": map[string]any{"vars": map[string]any{"value": "shared"}}}
	first, second := atlantisStack("dev", component), atlantisStack("dev", component)
	first["imports"] = []string{"shared", "a"}
	second["imports"] = []string{"shared", "b"}
	stacks := map[string]any{"primary": first, "extra": second}
	out, err := generateAtlantisProjects(atlantisTestConfig(t), "", &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.ElementsMatch(t, []string{"components/terraform/app/**/*", "atmos.yaml", "atlantis.yaml", "atmos.d/**/*", ".atmos.d/**/*", "stacks/primary.yaml", "stacks/extra.yaml", "stacks/shared.yaml", "stacks/a.yaml", "stacks/b.yaml"}, out.Projects[0].Autoplan.WhenModified)
}

func TestAtlantisOutputPreservedOnError(t *testing.T) {
	fixture, err := filepath.Abs("../../tests/fixtures/scenarios/atlantis-generate-repo-config")
	require.NoError(t, err)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", fixture)
	t.Setenv("ATMOS_BASE_PATH", fixture)
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	output := filepath.Join(t.TempDir(), "atlantis.yaml")
	require.NoError(t, os.WriteFile(output, []byte("previous config"), 0o600))
	err = ExecuteAtlantisGenerateRepoConfig(&config, output, "nonexistent", "", nil, nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	require.Equal(t, "previous config", string(data))
	err = ExecuteAtlantisGenerateRepoConfig(&config, filepath.Join(output, "subdir", "atlantis.yaml"), "config-1", "project-1", nil, nil)
	require.Error(t, err)
}
