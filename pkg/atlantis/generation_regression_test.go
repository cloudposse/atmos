package atlantis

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
	local := map[string]any{"config_template": map[string]any{"version": 3, "parallel_plan": true}}
	paths := atlantisTestPaths(t)
	got, err := generateProjects(config, paths, TemplateOptions{}, deployment("a", "dev", "alpha", local), deployment("b", "qa", "beta", nil))
	require.NoError(t, err)
	assert.Equal(t, 3, got.Version)
	for _, v := range []int{-1, 0, 1, 4} {
		config.Integrations.Atlantis.ConfigTemplates["global"] = schema.AtlantisRepoConfig{Version: &v}
		_, err = generateProjects(config, paths, TemplateOptions{ConfigTemplate: "global"})
		assert.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	}
}

func TestAtlantisParallelDeploymentWorkdirs(t *testing.T) {
	for _, repo := range []schema.AtlantisRepoConfig{{ParallelPlan: true}, {ParallelApply: true}} {
		config := &schema.AtmosConfiguration{}
		config.Integrations.Atlantis.ConfigTemplates = map[string]schema.AtlantisRepoConfig{"parallel": repo}
		app := deployment("dev", "dev", "app", nil)
		app.ComponentSection = map[string]any{}
		other := deployment("qa", "qa", "other", nil)
		other.BaseComponentPath = "app"
		paths := atlantisTestPaths(t)
		_, err := generateProjects(config, paths, TemplateOptions{}, app, other)
		require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
		app.ComponentSection["provision"] = map[string]any{"workdir": map[string]any{"enabled": true}}
		out, err := generateProjects(config, paths, TemplateOptions{}, app, other)
		require.NoError(t, err)
		assert.Len(t, out.Projects, 2)
	}
}

func TestAtlantisUnnamedProject(t *testing.T) {
	custom := func(dir, workspace string) map[string]any {
		return map[string]any{"project_template": map[string]any{"dir": dir, "workspace": workspace}}
	}
	cfg := &schema.AtmosConfiguration{}
	paths := atlantisTestPaths(t)
	dev := deployment("dev", "dev", "first", custom("./infra", ""))
	out, err := generateProjects(cfg, paths, TemplateOptions{}, dev)
	require.NoError(t, err)
	data, err := yaml.Marshal(out.Projects[0])
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, yaml.Unmarshal(data, &fields))
	assert.NotContains(t, fields, "name")
	_, err = generateProjects(cfg, paths, TemplateOptions{}, dev, deployment("qa", "qa", "second", custom("infra", "default")))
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
