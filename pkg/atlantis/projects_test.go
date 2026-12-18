package atlantis

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func atlantisTestPaths(t *testing.T) *atlantisPaths {
	t.Helper()
	root := t.TempDir()
	return &atlantisPaths{repository: root, commandDir: root, terraformDir: filepath.Join(root, "components", "terraform"), stacksDir: filepath.Join(root, "stacks")}
}

func deployment(file, stack, name string, settings map[string]any) *schema.ConfigAndStacksInfo {
	return &schema.ConfigAndStacksInfo{
		Stack:                    file,
		ContextPrefix:            stack,
		ComponentFromArg:         name,
		ComponentSettingsSection: map[string]any{"atlantis": settings},
		TerraformWorkspace:       "default",
	}
}

func generateProjects(config *schema.AtmosConfiguration, paths *atlantisPaths, opts TemplateOptions, inputs ...*schema.ConfigAndStacksInfo) (*schema.AtlantisConfigOutput, error) {
	g, err := newGenerator(config, paths, opts)
	if err != nil {
		return nil, err
	}
	for _, info := range inputs {
		if _, err := g.AddProject(info, nil); err != nil {
			return nil, err
		}
	}
	return g.RepoConfig(), nil
}

func TestAtlantisDefaultProjects(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.commandDir = filepath.Join(paths.repository, "deploy")
	require.NoError(t, os.MkdirAll(paths.stacksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, "common.yml"), []byte("{}"), 0o600))
	gen, err := newGenerator(&schema.AtmosConfiguration{}, paths, TemplateOptions{})
	require.NoError(t, err)
	app := deployment("orgs/dev", "Dev & QA", "web/app", nil)
	app.BaseComponentPath = "shared/app"
	first, err := gen.AddProject(app, []string{"common", "common"})
	require.NoError(t, err)
	_, err = gen.AddProject(deployment("orgs/prod", "orgs/prod", "hello", nil), nil)
	require.NoError(t, err)
	out := gen.RepoConfig()
	require.Len(t, out.Projects, 2)
	assert.Equal(t, 3, out.Version)
	assert.Nil(t, out.Autodiscover)
	p := out.Projects[0]
	assert.Equal(t, "dev-qa-web-app", p.Name)
	assert.Equal(t, "deploy", p.Dir)
	assert.Equal(t, "default", p.Workspace)
	assert.Equal(t, []string{"approved"}, p.ApplyRequirements)
	assert.ElementsMatch(t, []string{"../components/terraform/shared/app/**/*", "../stacks/orgs/dev.yaml", "../stacks/common.yml"}, p.Autoplan.WhenModified)
	require.Len(t, out.Workflows, 1)
	assert.Equal(t, "atmos", p.Workflow)
	assert.Equal(t, atlantisWorkflow(), out.Workflows[p.Workflow])
	assert.Equal(t, "orgs-prod-hello", out.Projects[1].Name)
	assert.Equal(t, "default", out.Projects[1].Workspace)
	assert.Equal(t, p.Workflow, out.Projects[1].Workflow)
	require.NoError(t, first.AddManifest("extra", nil))
	assert.Contains(t, gen.RepoConfig().Projects[0].Autoplan.WhenModified, "../stacks/extra.yaml")
	assert.NotContains(t, gen.RepoConfig().Projects[1].Autoplan.WhenModified, "../stacks/extra.yaml")
}

func TestAtlantisSelectedWorkflowTemplates(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Integrations.Atlantis = schema.Atlantis{
		ConfigTemplates:   map[string]schema.AtlantisRepoConfig{"configured": {Version: new(3), ParallelPlan: true}},
		ProjectTemplates:  map[string]schema.AtlantisProjectConfig{"configured": {Name: "{stack}-{component}", Dir: "{component-path}", Workspace: "{workspace}", Workflow: "{stack}-workflow", Autoplan: schema.AtlantisProjectAutoplanConfig{WhenModified: []string{"{component-path}/*.tf"}}}},
		WorkflowTemplates: map[string]any{"qa-workflow": "global", "unused": "unused"},
	}
	dev := deployment("a", "dev", "app", map[string]any{"workflow_templates": map[string]any{"dev-workflow": "dev"}})
	qa := deployment("z", "qa", "app", nil)
	paths := atlantisTestPaths(t)
	out, err := generateProjects(config, paths, TemplateOptions{}, dev, qa)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"dev-workflow": "dev", "qa-workflow": "global"}, out.Workflows)
	references := make(map[string]string, len(out.Projects))
	for _, project := range out.Projects {
		references[project.Name] = project.Workflow
	}
	require.Len(t, out.Projects, 2)
	assert.Equal(t, map[string]string{"dev-app": "dev-workflow", "qa-app": "qa-workflow"}, references)
	assert.True(t, out.ParallelPlan)
	assert.Equal(t, "components/terraform/app", out.Projects[0].Dir)
	assert.Equal(t, []string{"components/terraform/app/*.tf"}, out.Projects[0].Autoplan.WhenModified)
	assert.Equal(t, []string{"{component-path}/*.tf"}, config.Integrations.Atlantis.ProjectTemplates["configured"].Autoplan.WhenModified)
	out, err = generateProjects(config, paths, TemplateOptions{})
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
	stacked := func(dev, qa map[string]any) []*schema.ConfigAndStacksInfo {
		return []*schema.ConfigAndStacksInfo{deployment("dev", "dev", "app", dev), deployment("qa", "qa", "app", qa)}
	}
	paths := atlantisTestPaths(t)
	local := map[string]any{"project_template_name": "x", "config_template_name": "modern", "config_template": map[string]any{"version": 2}, "project_template": map[string]any{"name": "local-{stack}"}}
	out, err := generateProjects(config, paths, TemplateOptions{}, stacked(local, local)...)
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)
	assert.Equal(t, "local-qa", out.Projects[1].Name)
	out, err = generateProjects(config, paths, TemplateOptions{ConfigTemplate: "modern", ProjectTemplate: "x"}, stacked(local, local)...)
	require.NoError(t, err)
	assert.Equal(t, 3, out.Version)
	assert.Equal(t, "x-dev", out.Projects[0].Name)
	assert.Equal(t, "server-side", out.Projects[0].Workflow)
	assert.Empty(t, out.Workflows)
	opts := TemplateOptions{ProjectTemplate: "x"}
	_, err = generateProjects(config, paths, opts, stacked(nil, nil)...)
	assert.ErrorContains(t, err, "--config-template")
	var calls []string
	opts = TemplateOptions{Choose: func(kind string, names []string) (string, error) { calls = append(calls, kind); return names[0], nil }}
	out, err = generateProjects(config, paths, opts, stacked(nil, nil)...)
	require.NoError(t, err)
	assert.Equal(t, 2, out.Version)
	assert.Equal(t, []string{"config", "project"}, calls)
	sentinel := errors.New("canceled")
	opts.Choose = func(string, []string) (string, error) { return "", sentinel }
	_, err = generateProjects(config, paths, opts, stacked(nil, nil)...)
	assert.ErrorIs(t, err, sentinel)
	_, err = generateProjects(config, paths, TemplateOptions{ConfigTemplate: "bad"})
	assert.ErrorContains(t, err, "bad")
	_, err = generateProjects(config, paths, TemplateOptions{ProjectTemplate: "bad"})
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
			_, err := generateProjects(config, paths, TemplateOptions{}, stacked(local, test.settings)...)
			assert.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
			assert.ErrorContains(t, err, test.message)
		})
	}
}

func TestAtlantisProjectConflicts(t *testing.T) {
	paths := atlantisTestPaths(t)
	tm := func(project, workflow string, definition any) map[string]any {
		return map[string]any{"project_template": map[string]any{"name": project, "dir": ".", "workspace": "default", "workflow": workflow}, "workflow_templates": map[string]any{workflow: definition}}
	}
	for _, tc := range []struct {
		name, first, second string
		a, b                map[string]any
		want                error
	}{
		{"sanitized names", "QA", "qa", nil, nil, errUtils.ErrAtlantisProjectConflict},
		{"custom project name", "dev", "qa", tm("same", "", ""), tm("same", "", ""), errUtils.ErrAtlantisProjectConflict},
		{"unnamed in a shared workspace", "dev", "qa", tm("", "", ""), tm("other", "", ""), errUtils.ErrAtlantisProjectConflict},
		{"workflow conflict", "dev", "qa", tm("a", "shared", "a"), tm("b", "shared", "b"), errUtils.ErrAtlantisWorkflowConflict},
		{"reuse identical workflow", "dev", "qa", tm("a", "shared", "same"), tm("b", "shared", "same"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := generateProjects(&schema.AtmosConfiguration{}, paths, TemplateOptions{}, deployment("a", tc.first, "app", tc.a), deployment("b", tc.second, "app", tc.b))
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestAtlantisOutsideRepository(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.terraformDir = t.TempDir()
	_, err := generateProjects(&schema.AtmosConfiguration{}, paths, TemplateOptions{}, deployment("dev", "dev", "app", nil))
	assert.ErrorContains(t, err, "outside the repository")
}

func TestAtlantisPathErrors(t *testing.T) {
	paths := atlantisTestPaths(t)
	// A relative target cannot be compared with the absolute checkout root.
	root, err := filepath.EvalSymlinks(paths.repository)
	require.NoError(t, err)
	_, cause := filepath.Rel(root, "relative-target")
	require.Error(t, cause)
	_, err = paths.relativeToRepository("relative-target")
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	require.ErrorContains(t, err, cause.Error())
	// An actual file blocks traversal to a manifest with the same basename.
	require.NoError(t, os.MkdirAll(paths.stacksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, "blocked"), []byte(""), 0o600))
	_, err = paths.watchPaths("components/app", "blocked/stack", nil)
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
			paths.configDirs = []string{link.dir}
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

func TestAtlantisPathsBeforeGitInit(t *testing.T) {
	dir := t.TempDir()
	paths, err := newAtlantisPaths(&schema.AtmosConfiguration{CliConfigPath: dir})
	require.NoError(t, err)
	assert.Equal(t, dir, paths.repository)
	assert.Equal(t, dir, paths.commandDir)
}

func TestWorkflowReferenceAndDefinition(t *testing.T) {
	local := deployment("a", "dev", "app", map[string]any{
		"project_template":   map[string]any{"name": "defined", "workflow": "shared"},
		"workflow_templates": map[string]any{"shared": map[string]any{"plan": "steps"}},
	})
	reference := deployment("b", "qa", "app", map[string]any{
		"project_template": map[string]any{"name": "referenced", "workflow": "shared"},
	})
	for _, order := range [][]*schema.ConfigAndStacksInfo{{local, reference}, {reference, local}} {
		out, err := generateProjects(&schema.AtmosConfiguration{}, atlantisTestPaths(t), TemplateOptions{}, order...)
		require.NoError(t, err)
		require.Len(t, out.Projects, 2)
		require.Equal(t, map[string]any{"shared": map[string]any{"plan": "steps"}}, out.Workflows)
	}
}

func TestManifestTemplateWatches(t *testing.T) {
	paths := atlantisTestPaths(t)
	require.NoError(t, os.MkdirAll(paths.stacksDir, 0o755))
	for _, name := range []string{"base.yaml.tmpl", "shared.yml.tmpl", "common.yaml", "common.yml", "double.yaml.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(paths.stacksDir, name), []byte("{}"), 0o600))
	}
	got, err := paths.watchManifests("base.yaml", []string{"shared.yml", "common", "double.yaml"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"stacks/base.yaml.tmpl", "stacks/shared.yml.tmpl", "stacks/common.yaml", "stacks/common.yml", "stacks/double.yaml.yaml"}, got)
}

func TestExplicitConfigPaths(t *testing.T) {
	paths := atlantisTestPaths(t)
	paths.commandDir = filepath.Join(paths.repository, "deploy")
	require.NoError(t, os.Mkdir(paths.commandDir, 0o755))
	target := filepath.Join(paths.repository, "inputs.yaml")
	require.NoError(t, os.WriteFile(target, []byte("{}"), 0o600))
	external := filepath.Join(t.TempDir(), "external.yaml")
	require.NoError(t, os.WriteFile(external, []byte("{}"), 0o600))
	watches, err := paths.watchConfigs([]string{target, external})
	require.NoError(t, err)
	require.Equal(t, []string{"../inputs.yaml"}, watches)
	paths.configDirs = []string{paths.repository}
	paths.configWatches = []string{"../inputs.yaml", "../.atmos.d/ops/team.yaml"}
	patterns, err := paths.watchPaths("components/app", "dev", nil)
	require.NoError(t, err)
	require.NotContains(t, patterns, "atmos.yaml")
	require.Contains(t, patterns, "../inputs.yaml")
	require.Contains(t, patterns, "../.atmos.d/**/*")
	require.NotContains(t, patterns, "../.atmos.d/ops/team.yaml")
	_, err = paths.configArgument("--config", external)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)

	link := filepath.Join(paths.commandDir, "selected.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("creating config symlinks requires symlink support: %v", err)
	}
	watches, err = paths.watchConfigs([]string{link})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"../inputs.yaml", "selected.yaml"}, watches)
	arg, err := paths.configArgument("--config", link)
	require.NoError(t, err)
	require.Equal(t, "--config=selected.yaml", arg)
	dirAlias := filepath.Join(paths.repository, "alias")
	require.NoError(t, os.Symlink(paths.commandDir, dirAlias))
	arg, err = paths.configArgument("--config", filepath.Join(dirAlias, "selected.yaml"))
	require.NoError(t, err)
	require.Equal(t, "--config=../alias/selected.yaml", arg)
	watches, err = paths.watchConfigs([]string{filepath.Join(dirAlias, "selected.yaml")})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"../inputs.yaml", "selected.yaml", "../alias"}, watches)
}

func TestAtlantisConfigSelectionWatches(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "settings")
	require.NoError(t, os.Mkdir(dir, 0o755))
	hidden := filepath.Join(dir, ".atmos.yaml")
	explicit := filepath.Join(root, "custom.yaml")
	for _, file := range []string{hidden, explicit} {
		require.NoError(t, os.WriteFile(file, []byte("{}"), 0o600))
	}

	watches := func(t *testing.T, sources schema.CLIConfigSources) []string {
		t.Helper()
		paths, err := newAtlantisPaths(&schema.AtmosConfiguration{
			BasePathConfigDir:      root,
			StacksBaseAbsolutePath: filepath.Join(root, "stacks"),
			CLIConfigSources:       sources,
		})
		require.NoError(t, err)
		patterns, err := paths.watchPaths("components/app", "dev", nil)
		require.NoError(t, err)
		return patterns
	}

	mixed := watches(t, schema.CLIConfigSources{
		SelectedDirs:  []string{dir},
		SelectedFiles: []string{explicit},
		Loaded:        []string{explicit, hidden},
	})
	assert.Contains(t, mixed, "settings/atmos.yaml")
	assert.Contains(t, mixed, "settings/.atmos.yaml")
	assert.Contains(t, mixed, "custom.yaml")
	assert.NotContains(t, mixed, "atmos.yaml")
	assert.NotContains(t, mixed, ".atmos.yaml")

	// Selecting the same hidden file by name excludes its higher-priority sibling.
	fileOnly := watches(t, schema.CLIConfigSources{SelectedFiles: []string{hidden}, Loaded: []string{hidden}})
	assert.Contains(t, fileOnly, "settings/.atmos.yaml")
	assert.NotContains(t, fileOnly, "settings/atmos.yaml")

	t.Run("directory symlink", func(t *testing.T) {
		alias := filepath.Join(root, "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Skipf("creating a directory symlink requires symlink support: %v", err)
		}
		patterns := watches(t, schema.CLIConfigSources{
			SelectedDirs: []string{alias},
			Loaded:       []string{filepath.Join(alias, ".atmos.yaml")},
		})
		assert.Contains(t, patterns, "alias")
		assert.Contains(t, patterns, "settings/.atmos.yaml")
		assert.Contains(t, patterns, "settings/atmos.yaml")
	})
}
