package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAtlantisTemplateVersion(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Integrations.Atlantis.ConfigTemplates = map[string]schema.AtlantisRepoConfig{"global": {ParallelPlan: true}}
	local := map[string]any{"settings": map[string]any{"atlantis": map[string]any{"config_template": map[string]any{"version": 3, "parallel_plan": true}}}}
	stacks := map[string]any{"a": atlantisStack("dev", map[string]any{"alpha": local}), "b": atlantisStack("qa", map[string]any{"beta": map[string]any{}})}
	paths := atlantisTestPaths(t)
	got, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	assert.Equal(t, 3, got.Version)
	for _, v := range []int{-1, 0, 1, 4} {
		config.Integrations.Atlantis.ConfigTemplates["global"] = schema.AtlantisRepoConfig{Version: &v}
		_, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{configTemplate: "global"}, nil)
		assert.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	}
}

func TestAtlantisAffectedLogicalNameCollidesWithFilename(t *testing.T) {
	stacks := map[string]any{"qa": atlantisStack("dev", map[string]any{"app": map[string]any{}}), "orgs/b": atlantisStack("qa", map[string]any{"app": map[string]any{}})}
	opts := &atlantisGenerationOptions{affectedProjects: map[[2]string]bool{{"qa", "app"}: true}}
	output, err := generateAtlantisProjects(&schema.AtmosConfiguration{}, atlantisTestPaths(t), opts, stacks)
	require.NoError(t, err)
	require.Len(t, output.Projects, 1)
	assert.Equal(t, "qa-app", output.Projects[0].Name)
}

func TestAtlantisParallelDeploymentWorkdirs(t *testing.T) {
	for _, repo := range []schema.AtlantisRepoConfig{{ParallelPlan: true}, {ParallelApply: true}} {
		config := &schema.AtmosConfiguration{}
		config.Integrations.Atlantis.ConfigTemplates = map[string]schema.AtlantisRepoConfig{"parallel": repo}
		app := map[string]any{}
		stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{"app": app}), "qa": atlantisStack("qa", map[string]any{"other": map[string]any{"component": "app"}})}
		paths := atlantisTestPaths(t)
		_, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
		require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
		app["provision"] = map[string]any{"workdir": map[string]any{"enabled": true}}
		out, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
		require.NoError(t, err)
		assert.Len(t, out.Projects, 2)
	}
}

func TestAtlantisUnnamedProject(t *testing.T) {
	custom := func(dir, workspace string) map[string]any {
		return map[string]any{"settings": map[string]any{"atlantis": map[string]any{"project_template": map[string]any{"dir": dir, "workspace": workspace}}}}
	}
	cfg := &schema.AtmosConfiguration{}
	paths := atlantisTestPaths(t)
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{"first": custom("./infra", "")})}
	out, err := generateAtlantisProjects(cfg, paths, &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	data, err := yaml.Marshal(out.Projects[0])
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, yaml.Unmarshal(data, &fields))
	assert.NotContains(t, fields, "name")
	stacks["qa"] = atlantisStack("qa", map[string]any{"second": custom("infra", "default")})
	_, err = generateAtlantisProjects(cfg, paths, &atlantisGenerationOptions{}, stacks)
	assert.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
}

func TestAtlantisWatchConfiguredOutputAndBothExtensions(t *testing.T) {
	p := atlantisTestPaths(t)
	p.commandDir = filepath.Join(p.repository, "infra")
	require.NoError(t, os.MkdirAll(p.stacksDir, 0o755))
	for _, ext := range []string{".yaml", ".yml"} {
		require.NoError(t, os.WriteFile(filepath.Join(p.stacksDir, "dev"+ext), nil, 0o600))
	}
	out := filepath.Join(p.repository, "ci", "projects.yaml")
	require.NoError(t, p.setOutputPath(out))
	got, err := p.watchPaths("components/terraform/app", "dev", nil)
	require.NoError(t, err)
	assert.Contains(t, got, "../ci/projects.yaml")
	assert.NotContains(t, got, "../atlantis.yaml")
	assert.Contains(t, got, "../stacks/dev.yaml")
	assert.Contains(t, got, "../stacks/dev.yml")
}
