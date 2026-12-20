package atlantis_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/naming"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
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
		out, err := atlantis.Generate(config, "", &atlantis.Options{Stacks: []string{selector}}, stacks, naming.Resolver{})
		require.NoError(t, err)
		require.Len(t, out.Projects, 1)
		assert.Equal(t, "dev-app", out.Projects[0].Name)
	}
	out, err := atlantis.Generate(config, "", &atlantis.Options{Components: []string{"absent"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	assert.Empty(t, out.Projects)
	assert.Equal(t, "disabled", out.Autodiscover.Mode)
}

func TestAtlantisConflictingDeploymentAcrossFiles(t *testing.T) {
	stacks := map[string]any{"a": atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"value": "first"}}}), "b": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	_, err := atlantis.Generate(atlantisTestConfig(t), "", &atlantis.Options{}, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
}

func TestAtlantisAffectedLogicalNameCollidesWithFilename(t *testing.T) {
	stacks := map[string]any{"qa": atlantisStack("dev", map[string]any{"app": map[string]any{}}), "orgs/b": atlantisStack("qa", map[string]any{"app": map[string]any{}})}
	opts := &atlantis.Options{AffectedProjects: map[[2]string]bool{{"qa", "app"}: true}}
	output, err := atlantis.Generate(atlantisTestConfig(t), "", opts, stacks, naming.Resolver{})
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
	opts := atlantis.Options{Selectors: tags.Selector{Labels: map[string]string{"managed": "yes"}}, Stacks: []string{"dev"}}
	out, err := atlantis.Generate(config, "", &opts, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.Equal(t, "dev-app", out.Projects[0].Name)
	opts.Stacks = nil
	_, err = atlantis.Generate(config, "", &opts, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestAtlantisIdenticalDeploymentAcrossFiles(t *testing.T) {
	stack := func(source string) map[string]any {
		return atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"value": "shared"}, "sources": []string{source}}})
	}
	first, second := stack("a"), stack("b")
	first["imports"] = []string{"shared", "a"}
	second["imports"] = []string{"shared", "b"}
	stacks := map[string]any{"primary": first, "extra": second}
	out, err := atlantis.Generate(atlantisTestConfig(t), "", &atlantis.Options{}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.ElementsMatch(t, []string{"components/terraform/app/**/*", "stacks/primary.yaml", "stacks/extra.yaml", "stacks/shared.yaml", "stacks/a.yaml", "stacks/b.yaml"}, out.Projects[0].Autoplan.WhenModified)
}

func TestAtlantisAffectedProjects(t *testing.T) {
	affected := []schema.Affected{
		{ComponentType: "terraform", Component: "app", Stack: "dev"},
		{ComponentType: "terraform", Component: "db", Stack: "prod"},
		{ComponentType: "helmfile", Component: "app", Stack: "prod"},
	}
	assert.Equal(t, map[[2]string]bool{{"dev", "app"}: true, {"prod", "db"}: true}, atlantis.AffectedProjects(affected))
}

func TestSharedWorkflowProjectDependencies(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{}
	for _, stage := range []string{"demo", "qa"} {
		stack := atlantisStack(stage, map[string]any{"hello": map[string]any{}})
		stack["imports"] = []string{"common", "catalog/" + stage}
		stacks["deploy/"+stage] = stack
	}
	out, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 2)
	require.Len(t, out.Workflows, 1)
	require.Equal(t, map[string]any{
		"plan":  map[string]any{"steps": []any{map[string]any{"run": "atmos terraform plan"}}},
		"apply": map[string]any{"steps": []any{map[string]any{"run": "atmos terraform apply"}}},
	}, out.Workflows["atmos"])
	again, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Equal(t, out, again)
	for i, stage := range []string{"demo", "qa"} {
		p := out.Projects[i]
		require.Equal(t, stage+"-hello", p.Name)
		assert.Equal(t, "atmos", p.Workflow)
		assert.True(t, p.Autoplan.Enabled)
		assert.ElementsMatch(t, []string{
			"components/terraform/hello/**/*",
			"stacks/common.yaml", "stacks/catalog/" + stage + ".yaml", "stacks/deploy/" + stage + ".yaml",
		}, p.Autoplan.WhenModified)
		selected := atlantis.Project{Name: p.Name, Dir: p.Dir, Workspace: p.Workspace}
		component, logical, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
		require.NoError(t, err)
		assert.Equal(t, "hello", component)
		assert.Equal(t, stage, logical)
		selected.Workspace = "wrong"
		_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
		require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	}
}

func TestAtlantisNativeDependencies(t *testing.T) {
	config := atlantisTestConfig(t)
	deps := map[string]any{
		"components": []any{map[string]any{"component": "vpc", "stack": "shared", "required": "true"}},
		"files":      []any{"policies/*.json", "config/app.yaml"},
		"folders":    []any{"modules/shared"},
	}
	stacks := map[string]any{
		"deploy/demo":   atlantisStack("demo", map[string]any{"app": map[string]any{"dependencies": deps}}),
		"deploy/shared": atlantisStack("shared", map[string]any{"vpc": map[string]any{}}),
	}
	out, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 2)
	app, vpc := out.Projects[0], out.Projects[1]
	assert.Equal(t, []string{"shared-vpc"}, app.DependsOn)
	assert.Greater(t, app.ExecutionOrderGroup, vpc.ExecutionOrderGroup)
	assert.ElementsMatch(t, []string{"components/terraform/app/**/*", "stacks/deploy/demo.yaml", "policies/*.json", "config/app.yaml", "modules/shared/**/*"}, app.Autoplan.WhenModified)
	assert.ElementsMatch(t, []string{"components/terraform/vpc/**/*", "stacks/deploy/shared.yaml"}, vpc.Autoplan.WhenModified)
	_, err = atlantis.Generate(config, "", &atlantis.Options{Stacks: []string{"demo"}}, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestResolveSelectedParallelProject(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ConfigTemplates = map[string]schema.AtlantisRepoConfig{"parallel": {ParallelPlan: true}}
	stacks := map[string]any{
		"dev": atlantisStack("dev", map[string]any{"app": map[string]any{}}),
		"qa":  atlantisStack("qa", map[string]any{"app": map[string]any{}}),
	}
	_, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	out, err := atlantis.Generate(config, "", &atlantis.Options{Stacks: []string{"dev"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	p := out.Projects[0]
	name, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &atlantis.Project{
		Name: p.Name, Dir: p.Dir, Workspace: p.Workspace,
	})
	require.NoError(t, err)
	assert.Equal(t, "app", name)
	assert.Equal(t, "dev", stack)
}

func TestResolveCustomProjectIdentity(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ProjectTemplates = map[string]schema.AtlantisProjectConfig{
		"other":  {Name: "other-{stack}", Dir: "other", Workspace: "other"},
		"custom": {Name: "infra-{stack}", Dir: "infra", Workspace: "custom"},
	}
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	selected := atlantis.Project{Name: "infra-dev", Dir: "infra", Workspace: "custom"}
	name, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
	require.NoError(t, err)
	assert.Equal(t, "app", name)
	assert.Equal(t, "dev", stack)
	selected.Dir = "elsewhere"
	_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestResolveInlineProjectTemplateTakesPrecedence(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ProjectTemplates = map[string]schema.AtlantisProjectConfig{
		"infra": {Name: "infra-{stack}", Dir: "infra", Workspace: "custom"},
	}
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{
		"vpc": map[string]any{},
		"app": map[string]any{"settings": map[string]any{"atlantis": map[string]any{
			"project_template": map[string]any{"name": "app-{stack}", "dir": "infra", "workspace": "custom"},
		}}},
	})}
	name, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &atlantis.Project{
		Name: "infra-dev", Dir: "infra", Workspace: "custom",
	})
	require.NoError(t, err)
	assert.Equal(t, "vpc", name)
	assert.Equal(t, "dev", stack)
}

func TestAtlantisDependencyStackTemplate(t *testing.T) {
	config := atlantisTestConfig(t)
	dep := map[string]any{"component": "vpc", "stack": "{{ .vars.target }}"}
	app := map[string]any{
		"vars":         map[string]any{"target": "shared"},
		"dependencies": map[string]any{"components": []any{dep}},
	}
	stacks := map[string]any{
		"demo":   atlantisStack("demo", map[string]any{"app": app}),
		"shared": atlantisStack("shared", map[string]any{"vpc": map[string]any{}}),
	}
	out, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 2)
	assert.Equal(t, []string{"shared-vpc"}, out.Projects[0].DependsOn)
	dep["stack"] = "{{ .vars.missing }}"
	_, err = atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrDependencyResolution)
}

func TestResolveExplicitProjectTemplate(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ProjectTemplates = map[string]schema.AtlantisProjectConfig{
		"infra": {Name: "infra-{stack}", Dir: "infra", Workspace: "custom", Workflow: "atmos"},
		"named": {Name: "named-{stack}", Dir: "infra", Workspace: "custom"},
	}
	config.Integrations.Atlantis.WorkflowTemplates = map[string]any{"atmos": map[string]any{
		"plan":  map[string]any{"steps": []any{map[string]any{"run": "atmos terraform plan"}}},
		"apply": map[string]any{"steps": []any{map[string]any{"run": "atmos terraform apply"}}},
	}}
	for label, settings := range map[string]map[string]any{
		"inline": {"project_template": map[string]any{"name": "local-{stack}", "dir": "infra", "workspace": "custom"}},
		"named":  {"project_template_name": "named"},
	} {
		t.Run(label, func(t *testing.T) {
			stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{
				"app": map[string]any{"settings": map[string]any{"atlantis": settings}},
			})}
			options := &atlantis.Options{Templates: atlantis.TemplateOptions{ProjectTemplate: "infra"}}
			out, err := atlantis.Generate(config, "", options, stacks, naming.Resolver{})
			require.NoError(t, err)
			require.Len(t, out.Projects, 1)
			project := out.Projects[0]
			workflow, ok := out.Workflows[project.Workflow].(map[string]any)
			require.True(t, ok)
			for _, action := range []string{"plan", "apply"} {
				stage, ok := workflow[action].(map[string]any)
				require.True(t, ok)
				steps, ok := stage["steps"].([]any)
				require.True(t, ok)
				require.Len(t, steps, 2)
				assert.Equal(t, map[string]any{"env": map[string]any{
					"name": atlantis.ProjectTemplateEnv, "value": "infra",
				}}, steps[0])
				assert.Equal(t, map[string]any{"run": "atmos terraform " + action}, steps[1])
			}
			selected := atlantis.Project{Name: project.Name, Dir: project.Dir, Workspace: project.Workspace, Template: "infra"}
			name, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
			require.NoError(t, err)
			assert.Equal(t, "app", name)
			assert.Equal(t, "dev", stack)
			selected.Template = ""
			_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
			require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
		})
	}
}

func TestResolveInteractiveDefaultProjectTemplate(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ProjectTemplates = map[string]schema.AtlantisProjectConfig{
		"plain":  {Name: "{component}", Dir: ".", Workspace: "default", Workflow: "atmos"},
		"prefix": {Name: "prefix-{component}", Dir: ".", Workspace: "default", Workflow: "atmos"},
	}
	config.Integrations.Atlantis.WorkflowTemplates = map[string]any{"atmos": map[string]any{
		"plan":  map[string]any{"steps": []any{map[string]any{"run": "atmos terraform plan"}}},
		"apply": map[string]any{"steps": []any{map[string]any{"run": "atmos terraform apply"}}},
	}}
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{
		"app":        map[string]any{},
		"prefix-app": map[string]any{},
		"local": map[string]any{"settings": map[string]any{"atlantis": map[string]any{
			"project_template": map[string]any{"name": "local-override", "dir": ".", "workspace": "default", "workflow": "atmos"},
		}}},
	})}
	options := &atlantis.Options{Templates: atlantis.TemplateOptions{
		Choose: func(kind string, names []string) (string, error) {
			require.Equal(t, "project", kind)
			require.Contains(t, names, "prefix")
			return "prefix", nil
		},
	}}
	out, err := atlantis.Generate(config, "", options, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 3)
	for _, action := range []string{"plan", "apply"} {
		workflow, ok := out.Workflows["atmos"].(map[string]any)
		require.True(t, ok)
		stage, ok := workflow[action].(map[string]any)
		require.True(t, ok)
		steps, ok := stage["steps"].([]any)
		require.True(t, ok)
		require.Len(t, steps, 2)
		assert.Equal(t, map[string]any{"env": map[string]any{
			"name": atlantis.DefaultProjectTemplateEnv, "value": "prefix",
		}}, steps[0])
	}
	for project, expected := range map[string]string{"prefix-app": "app", "local-override": "local"} {
		selected := atlantis.Project{Name: project, Dir: ".", Workspace: "default", DefaultTemplate: "prefix"}
		component, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &selected)
		require.NoError(t, err)
		assert.Equal(t, expected, component)
		assert.Equal(t, "dev", stack)
	}
}

func TestResolveProjectPreservesGeneratedScope(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{
		"app": map[string]any{},
		"unselected": map[string]any{"settings": map[string]any{"atlantis": map[string]any{
			"project_template_name": "missing",
		}}},
	})}
	out, err := atlantis.Generate(config, "", &atlantis.Options{Components: []string{"app"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	project := out.Projects[0]
	workflow := out.Workflows[project.Workflow].(map[string]any)
	for _, action := range []string{"plan", "apply"} {
		stage := workflow[action].(map[string]any)
		steps := stage["steps"].([]any)
		require.NotEmpty(t, steps)
		assert.Equal(t, map[string]any{"env": map[string]any{
			"name": atlantis.ProjectScopeEnv, "value": `[["dev","app","dev"]]`,
		}}, steps[0])
	}
	selected := &atlantis.Project{
		Name: project.Name, Dir: project.Dir, Workspace: project.Workspace, Scope: `[["dev","app","dev"]]`,
	}
	component, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.NoError(t, err)
	assert.Equal(t, "app", component)
	assert.Equal(t, "dev", stack)
	selected.Scope = ""
	_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestResolveProjectPreservesLargeLegacyScope(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	out, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	project := out.Projects[0]
	extra := strings.Repeat("a", 64*1024)
	selected := &atlantis.Project{
		Name: project.Name, Dir: project.Dir, Workspace: project.Workspace,
		Scope: `[["dev","app"],["unused","` + extra + `"]]`,
	}
	component, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.NoError(t, err)
	assert.Equal(t, "app", component)
	assert.Equal(t, "dev", stack)

	selected.Scope = `[["dev","app","dev"],["unused","unused","` + extra + `"]]`
	_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	require.ErrorContains(t, err, "scope exceeds")
}

func TestResolveProjectPreservesManifestScope(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{
		"a": atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"replicas": 1}}}),
		"b": atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"replicas": 2}}}),
	}
	out, err := atlantis.Generate(config, "", &atlantis.Options{Stacks: []string{"a"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	project := out.Projects[0]
	selected := &atlantis.Project{
		Name: project.Name, Dir: project.Dir, Workspace: project.Workspace,
		Scope: `[["dev","app","a"]]`,
	}
	component, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.NoError(t, err)
	assert.Equal(t, "app", component)
	assert.Equal(t, "dev", stack)
	selected.Scope = `[["dev","app","a"],["dev","app","b"]]`
	_, _, err = atlantis.ResolveProject(config, stacks, naming.Resolver{}, selected)
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
}

func TestScopedGenerationRequiresRepositoryWorkflow(t *testing.T) {
	config := atlantisTestConfig(t)
	config.Integrations.Atlantis.ProjectTemplates = map[string]schema.AtlantisProjectConfig{
		"server": {Name: "{stack}-{component}", Dir: ".", Workspace: "default", Workflow: "server-side"},
	}
	stacks := map[string]any{"dev": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	_, err := atlantis.Generate(config, "", nil, stacks, naming.Resolver{})
	require.NoError(t, err)
	_, err = atlantis.Generate(config, "", &atlantis.Options{Components: []string{"app"}}, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
	require.ErrorContains(t, err, "workflow_templates")
}

func TestLargeGenerationScopeUsesBoundedProjectWorkflows(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := make(map[string]any)
	const count = 300
	for i := range count {
		stack := fmt.Sprintf("stack-%03d", i)
		manifest := strings.Repeat("directory/", 25) + stack
		stacks[manifest] = atlantisStack(stack, map[string]any{"app": map[string]any{}})
	}
	out, err := atlantis.Generate(config, "", &atlantis.Options{Components: []string{"app"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, count)
	require.Len(t, out.Workflows, count)
	project := out.Projects[0]
	workflow := out.Workflows[project.Workflow].(map[string]any)
	step := workflow["plan"].(map[string]any)["steps"].([]any)[0].(map[string]any)
	scope := step["env"].(map[string]any)["value"].(string)
	require.Less(t, len(scope), 1024)
	component, stack, err := atlantis.ResolveProject(config, stacks, naming.Resolver{}, &atlantis.Project{
		Name: project.Name, Dir: project.Dir, Workspace: project.Workspace, Scope: scope,
	})
	require.NoError(t, err)
	assert.Equal(t, "app", component)
	assert.Equal(t, "stack-000", stack)
}
