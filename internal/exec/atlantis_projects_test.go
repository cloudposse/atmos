package exec

import (
	"errors"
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

func atlantisTestPaths(t *testing.T) *atlantisPaths {
	t.Helper()
	root := t.TempDir()
	return &atlantisPaths{repository: root, commandDir: root, terraformDir: filepath.Join(root, "components", "terraform"), stacksDir: filepath.Join(root, "stacks")}
}

func TestAtlantisDefaultProjects(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.commandDir = filepath.Join(paths.repository, "deploy")
	require.NoError(t, os.MkdirAll(paths.stacksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, "common.yml"), []byte("{}"), 0o600))
	explicit := atlantisStack("Dev & QA", map[string]any{
		"web/app":  map[string]any{"metadata": map[string]any{"component": "shared/app", "terraform_workspace": "default"}},
		"off":      map[string]any{"metadata": map[string]any{"enabled": false}},
		"abstract": map[string]any{"metadata": map[string]any{"type": "abstract"}},
		"bad":      42,
	})
	explicit["imports"] = []string{"common", "common"}
	stacks := map[string]any{"orgs/dev": explicit, "orgs/prod": atlantisStack("", map[string]any{"hello": map[string]any{"backend_type": "http"}})}
	out, err := generateAtlantisProjects(&schema.AtmosConfiguration{}, paths, &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	require.Len(t, out.Projects, 2)
	assert.Equal(t, 3, out.Version)
	assert.Nil(t, out.Autodiscover)
	p := out.Projects[0]
	assert.Equal(t, "dev-qa-web-app", p.Name)
	assert.Equal(t, "deploy", p.Dir)
	assert.Equal(t, "default", p.Workspace)
	assert.Equal(t, []string{"approved"}, p.ApplyRequirements)
	assert.ElementsMatch(t, []string{"../components/terraform/shared/app/**/*", "../stacks/orgs/dev.yaml", "../stacks/common.yml", "atmos.yaml", "../atlantis.yaml", "atmos.d/**/*", ".atmos.d/**/*", "../atmos.d/**/*", "../.atmos.d/**/*"}, p.Autoplan.WhenModified)
	assert.Equal(t, atlantisWorkflow("web/app", "Dev & QA"), out.Workflows[p.Workflow])
	assert.Contains(t, out.Workflows[p.Workflow].(map[string]any)["plan"].(map[string]any)["steps"].([]any)[0].(map[string]any)["run"], "'Dev & QA'")
	assert.Equal(t, "orgs-prod-hello", out.Projects[1].Name)
	assert.Equal(t, "default", out.Projects[1].Workspace)
	assert.Equal(t, atlantisWorkflow("hello", "orgs/prod"), out.Workflows[out.Projects[1].Workflow])
}

func TestAtlantisSelectedWorkflowTemplates(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Integrations.Atlantis = schema.Atlantis{
		ConfigTemplates:   map[string]schema.AtlantisRepoConfig{"configured": {Version: new(3), ParallelPlan: true}},
		ProjectTemplates:  map[string]schema.AtlantisProjectConfig{"configured": {Name: "{stack}-{component}", Dir: "{component-path}", Workspace: "{workspace}", Workflow: "{stack}-workflow", Autoplan: schema.AtlantisProjectAutoplanConfig{WhenModified: []string{"{component-path}/*.tf"}}}},
		WorkflowTemplates: map[string]any{"qa-workflow": "global", "unused": "unused"},
	}
	component := func(settings map[string]any) map[string]any {
		return map[string]any{"settings": map[string]any{"atlantis": settings}}
	}
	stacks := map[string]any{
		"a": atlantisStack("dev", map[string]any{"app": component(map[string]any{"workflow_templates": map[string]any{"dev-workflow": "dev"}})}),
		"z": atlantisStack("qa", map[string]any{"app": component(nil)}),
	}
	paths := atlantisTestPaths(t)
	out, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"dev-workflow": "dev", "qa-workflow": "global"}, out.Workflows)
	assert.True(t, out.ParallelPlan)
	assert.Equal(t, "components/terraform/app", out.Projects[0].Dir)
	assert.Equal(t, []string{"components/terraform/app/*.tf"}, out.Projects[0].Autoplan.WhenModified)
	assert.Equal(t, []string{"{component-path}/*.tf"}, config.Integrations.Atlantis.ProjectTemplates["configured"].Autoplan.WhenModified)
	for _, stack := range []string{"a", "dev"} {
		out, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{stacks: []string{stack}, components: []string{"app"}}, stacks)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"dev-workflow": "dev"}, out.Workflows)
	}
	out, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{affectedProjects: map[[2]string]bool{{"qa", "app"}: true}}, stacks)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"qa-workflow": "global"}, out.Workflows)
	out, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{components: []string{"absent"}}, stacks)
	require.NoError(t, err)
	assert.Empty(t, out.Projects)
	assert.Equal(t, "disabled", out.Autodiscover.Mode)
}

func TestAtlantisTemplatePrecedence(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Integrations.Atlantis = schema.Atlantis{
		ConfigTemplates:  map[string]schema.AtlantisRepoConfig{"legacy": {Version: new(2)}, "modern": {Version: new(3)}},
		ProjectTemplates: map[string]schema.AtlantisProjectConfig{"x": {Name: "x-{stack}", Workflow: "server-side"}, "y": {Name: "y-{stack}"}},
	}
	section := func(settings map[string]any) map[string]any {
		return map[string]any{"settings": map[string]any{"atlantis": settings}}
	}
	stacked := func(dev, qa map[string]any) map[string]any {
		return map[string]any{
			"dev": atlantisStack("", map[string]any{"app": section(dev)}),
			"qa":  atlantisStack("", map[string]any{"app": section(qa)}),
		}
	}
	paths := atlantisTestPaths(t)
	local := map[string]any{"project_template_name": "x", "config_template_name": "modern", "config_template": map[string]any{"version": 2}, "project_template": map[string]any{"name": "local-{stack}"}}
	out, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacked(local, local))
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)
	assert.Equal(t, "local-qa", out.Projects[1].Name)
	out, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{configTemplate: "modern", projectTemplate: "x"}, stacked(local, local))
	require.NoError(t, err)
	assert.Equal(t, 3, out.Version)
	assert.Equal(t, "x-dev", out.Projects[0].Name)
	assert.Equal(t, "server-side", out.Projects[0].Workflow)
	assert.Empty(t, out.Workflows)
	opts := atlantisGenerationOptions{projectTemplate: "x"}
	_, err = generateAtlantisProjects(config, paths, &opts, stacked(nil, nil))
	assert.ErrorContains(t, err, "--config-template")
	var calls []string
	opts = atlantisGenerationOptions{chooseTemplate: func(kind string, names []string) (string, error) { calls = append(calls, kind); return names[0], nil }}
	out, err = generateAtlantisProjects(config, paths, &opts, stacked(nil, nil))
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)
	assert.Equal(t, []string{"config", "project"}, calls)
	sentinel := errors.New("canceled")
	opts.chooseTemplate = func(string, []string) (string, error) { return "", sentinel }
	_, err = generateAtlantisProjects(config, paths, &opts, stacked(nil, nil))
	assert.ErrorIs(t, err, sentinel)
	_, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{configTemplate: "bad"}, nil)
	assert.ErrorContains(t, err, "bad")
	_, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{projectTemplate: "bad"}, nil)
	assert.ErrorContains(t, err, "bad")
	for _, test := range []struct {
		name     string
		settings map[string]any
		message  string
	}{
		{"missing selected project", map[string]any{"config_template_name": "legacy", "project_template_name": "missing"}, "missing"},
		{"missing selected config", map[string]any{"config_template_name": "missing"}, "missing"},
		{"mixed repo settings", map[string]any{"config_template_name": "modern", "project_template_name": "x"}, "--config-template"},
		{"bad inline project", map[string]any{"config_template_name": "legacy", "project_template": map[string]any{"name": []string{"not a string"}}}, "name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacked(local, test.settings))
			assert.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
			assert.ErrorContains(t, err, test.message)
		})
	}
}

func TestAtlantisProjectConflicts(t *testing.T) {
	paths := atlantisTestPaths(t)
	tm := func(project, workflow string, definition any) map[string]any {
		return map[string]any{"settings": map[string]any{"atlantis": map[string]any{"project_template": map[string]any{"name": project, "dir": ".", "workspace": "default", "workflow": workflow}, "workflow_templates": map[string]any{workflow: definition}}}}
	}
	for _, tc := range []struct {
		name, first, second string
		a, b                map[string]any
		want                error
	}{
		{"sanitized names", "QA", "qa", nil, nil, errUtils.ErrAtlantisProjectConflict},
		{"same deployment", "dev", "dev", map[string]any{"vars": map[string]any{"value": "first"}}, nil, errUtils.ErrAtlantisProjectConflict},
		{"custom project name", "dev", "qa", tm("same", "", ""), tm("same", "", ""), errUtils.ErrAtlantisProjectConflict},
		{"unnamed in a shared workspace", "dev", "qa", tm("", "", ""), tm("other", "", ""), errUtils.ErrAtlantisProjectConflict},
		{"workflow conflict", "dev", "qa", tm("a", "shared", "a"), tm("b", "shared", "b"), errUtils.ErrAtlantisWorkflowConflict},
		{"reuse identical workflow", "dev", "qa", tm("a", "shared", "same"), tm("b", "shared", "same"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := tc.a, tc.b
			if a == nil {
				a = map[string]any{}
			}
			if b == nil {
				b = map[string]any{}
			}
			_, err := generateAtlantisProjects(&schema.AtmosConfiguration{}, paths, &atlantisGenerationOptions{}, map[string]any{"a": atlantisStack(tc.first, map[string]any{"app": a}), "b": atlantisStack(tc.second, map[string]any{"app": b})})
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestAtlantisOutsideRepository(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.terraformDir = t.TempDir()
	_, err := generateAtlantisProjects(&schema.AtmosConfiguration{}, paths, &atlantisGenerationOptions{}, map[string]any{"dev": atlantisStack("", map[string]any{"app": map[string]any{}})})
	assert.ErrorContains(t, err, "outside the repository")
}

func TestAtlantisSelectorScope(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	paths := atlantisTestPaths(t)
	app := func(value string) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{"managed": value}}, "vars": map[string]any{"managed": "yes"}}
	}
	stacks := map[string]any{
		"dev": atlantisStack("", map[string]any{"app": app("{{ .vars.managed }}"), "skip": app("no")}),
		"qa":  atlantisStack("", map[string]any{"app": app("!env managed")}),
	}
	opts := atlantisGenerationOptions{selectors: AffectedFilter{Labels: map[string]string{"managed": "yes"}}, stacks: []string{"dev"}}
	out, err := generateAtlantisProjects(config, paths, &opts, stacks)
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.Equal(t, "dev-app", out.Projects[0].Name)
	opts.stacks = nil
	_, err = generateAtlantisProjects(config, paths, &opts, stacks)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestAtlantisPathErrors(t *testing.T) {
	paths := atlantisTestPaths(t)
	// An actual file blocks traversal to a manifest with the same basename.
	require.NoError(t, os.MkdirAll(paths.stacksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, "blocked"), []byte(""), 0o600))
	_, err := paths.watchPaths("components/app", "blocked/stack", nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	_, err = paths.watchPaths("components/app", "blocked/nested/stack", nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	// Windows may report a missing path and discover the blocking file on ascent.
	if _, cause := os.Stat(filepath.Join(paths.stacksDir, "blocked", "nested")); cause != nil && !errors.Is(cause, os.ErrNotExist) {
		var pathErr *os.PathError
		require.ErrorAs(t, err, &pathErr)
		assert.Equal(t, cause, pathErr)
	}
	const invalidName = "invalid\x00name"
	_, err = paths.watchPaths("components/app", invalidName, nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.Equal(t, filepath.Join(paths.stacksDir, invalidName+".yaml"), pathErr.Path)
	watches, err := paths.watchPaths("components/app", "missing/nested/stack", nil)
	require.NoError(t, err)
	assert.Contains(t, watches, "stacks/missing/nested/stack.yaml")
	_, err = paths.watchPaths("components/app", "../../../external", nil)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestAtlantisFragmentDirectoryRetarget(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.commandDir = filepath.Join(paths.repository, "deploy")
	require.NoError(t, os.Mkdir(paths.commandDir, 0o755))
	for _, target := range []string{"first", "second"} {
		require.NoError(t, os.Mkdir(filepath.Join(paths.repository, target), 0o755))
	}
	for _, link := range []struct{ dir, name, prefix string }{
		{paths.repository, "atmos.d", "../"}, {paths.commandDir, ".atmos.d", ""},
	} {
		t.Run(link.name, func(t *testing.T) {
			path := filepath.Join(link.dir, link.name)
			if err := os.Symlink(filepath.Join(paths.repository, "first"), path); err != nil {
				t.Skipf("creating a directory symlink requires symlink support: %v", err)
			}
			before, err := paths.watchPaths("components/app", "dev", nil)
			require.NoError(t, err)
			require.Contains(t, before, link.prefix+link.name)
			require.Contains(t, before, "../first/**/*")
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.Symlink(filepath.Join(paths.repository, "second"), path))
			after, err := paths.watchPaths("components/app", "dev", nil)
			require.NoError(t, err)
			require.Contains(t, after, link.prefix+link.name)
			require.Contains(t, after, "../second/**/*")
			require.NotContains(t, after, "../first/**/*")
			require.NoError(t, os.Remove(path))
		})
	}
}

func TestAtlantisInvalidNaming(t *testing.T) {
	paths := atlantisTestPaths(t)
	config := &schema.AtmosConfiguration{}
	stacks := map[string]any{"dev": atlantisStack("", map[string]any{"app": map[string]any{"metadata": map[string]any{"terraform_workspace_template": "{{ broken"}}})}
	_, err := generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
	require.Error(t, err)
	config.Stacks.NameTemplate = "{{ broken"
	_, err = generateAtlantisProjects(config, paths, &atlantisGenerationOptions{}, stacks)
	require.Error(t, err)
}

func TestAtlantisIdenticalDeploymentAcrossFiles(t *testing.T) {
	paths := atlantisTestPaths(t)
	component := map[string]any{"app": map[string]any{"vars": map[string]any{"value": "shared"}}}
	first, second := atlantisStack("dev", component), atlantisStack("dev", component)
	first["imports"] = []string{"shared", "a"}
	second["imports"] = []string{"shared", "b"}
	stacks := map[string]any{"primary": first, "extra": second}
	out, err := generateAtlantisProjects(&schema.AtmosConfiguration{}, paths, &atlantisGenerationOptions{}, stacks)
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.ElementsMatch(t, []string{"components/terraform/app/**/*", "atmos.yaml", "atlantis.yaml", "atmos.d/**/*", ".atmos.d/**/*", "stacks/primary.yaml", "stacks/extra.yaml", "stacks/shared.yaml", "stacks/a.yaml", "stacks/b.yaml"}, out.Projects[0].Autoplan.WhenModified)
}

func TestAtlantisPathsBeforeGitInit(t *testing.T) {
	dir := t.TempDir()
	paths, err := newAtlantisPaths(&schema.AtmosConfiguration{CliConfigPath: dir})
	require.NoError(t, err)
	assert.Equal(t, dir, paths.repository)
	assert.Equal(t, dir, paths.commandDir)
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
