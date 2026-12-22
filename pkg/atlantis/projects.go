package atlantis

import (
	"encoding/csv"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

// ProjectRef identifies a project in the generator that produced it.
type ProjectRef struct {
	generator *Generator
	index     int
}

// Generator accumulates Atlantis projects, workflows and repository settings in discovery order.
// Discard the generator if adding a deployment fails.
type Generator struct {
	config           *schema.AtmosConfiguration
	paths            *atlantisPaths
	configs          atlantisTemplates[schema.AtlantisRepoConfig]
	projects         atlantisTemplates[schema.AtlantisProjectConfig]
	repo             *schema.AtlantisRepoConfig
	deployments      map[string]string
	sharedDirs       map[string]bool
	workflowSources  map[string]string
	projectLocations map[[2]string]string
	output           schema.AtlantisConfigOutput
}

// NewGenerator validates configured paths and any explicitly selected templates.
func NewGenerator(config *schema.AtmosConfiguration, outputPath string, options TemplateOptions) (*Generator, error) {
	defer perf.Track(config, "atlantis.NewGenerator")()

	paths, err := newAtlantisPaths(config)
	if err != nil {
		return nil, err
	}
	if err = paths.setOutputPath(outputPath); err != nil {
		return nil, err
	}
	return newGenerator(config, paths, options)
}

func newGenerator(config *schema.AtmosConfiguration, paths *atlantisPaths, options TemplateOptions) (*Generator, error) {
	integration := config.Integrations.Atlantis
	gen := Generator{
		config:           config,
		paths:            paths,
		configs:          atlantisTemplates[schema.AtlantisRepoConfig]{kind: "config", definitions: integration.ConfigTemplates, selected: options.ConfigTemplate, choose: options.Choose},
		projects:         atlantisTemplates[schema.AtlantisProjectConfig]{kind: "project", definitions: integration.ProjectTemplates, selected: options.ProjectTemplate, choose: options.Choose},
		deployments:      map[string]string{},
		workflowSources:  map[string]string{},
		sharedDirs:       map[string]bool{},
		projectLocations: map[[2]string]string{},
		output:           schema.AtlantisConfigOutput{Version: 3, Projects: []schema.AtlantisProjectConfig{}, Workflows: map[string]any{}},
	}
	if err := gen.selectExplicitTemplates(); err != nil {
		return nil, err
	}
	return &gen, nil
}

// RepoConfig returns the assembled configuration after adding the selected deployments.
func (g *Generator) RepoConfig() *schema.AtlantisConfigOutput {
	defer perf.Track(g.config, "atlantis.Generator.RepoConfig")()

	if g.repo != nil {
		g.applyRepoSettings()
	}
	output := g.output
	if len(output.Projects) == 0 {
		output.Autodiscover = &schema.AtlantisAutodiscover{Mode: "disabled"}
	}
	return &output
}

func (g *Generator) checkParallelWorkdir(dir string, section map[string]any) error {
	if (!g.repo.ParallelPlan && !g.repo.ParallelApply) || provWorkdir.IsWorkdirEnabled(section) {
		return nil
	}
	if g.sharedDirs[dir] {
		return fmt.Errorf("%w: parallel Atlantis operations share Terraform directory %q; enable provision.workdir.enabled on the deployments or disable parallel_plan and parallel_apply", errUtils.ErrAtlantisRepositoryConfig, dir)
	}
	g.sharedDirs[dir] = true
	return nil
}

func (g *Generator) selectExplicitTemplates() error {
	if g.configs.selected != "" {
		repo, err := g.configs.lookup(g.configs.selected)
		if err != nil {
			return err
		}
		g.repo, err = normalizeAtlantisRepoConfig(repo)
		if err != nil {
			return err
		}
	}
	if g.projects.selected != "" {
		_, err := g.projects.lookup(g.projects.selected)
		return err
	}
	return nil
}

func (g *Generator) applyRepoSettings() {
	g.output.Version = *g.repo.Version
	g.output.Automerge = g.repo.Automerge
	g.output.DeleteSourceBranchOnMerge = g.repo.DeleteSourceBranchOnMerge
	g.output.ParallelPlan = g.repo.ParallelPlan
	g.output.ParallelApply = g.repo.ParallelApply
	g.output.AllowedRegexpPrefixes = g.repo.AllowedRegexpPrefixes
}

// AddProject renders a selected deployment using its resolved Atmos stack and workspace.
func (g *Generator) AddProject(info *schema.ConfigAndStacksInfo, imports []string) (ProjectRef, error) {
	defer perf.Track(g.config, "atlantis.Generator.AddProject")()

	context, err := g.projectContext(info)
	if err != nil {
		return ProjectRef{}, err
	}
	settings, _ := info.ComponentSettingsSection["atlantis"].(map[string]any)
	if err := g.addProject(info.Stack, info.ComponentFromArg, context, imports, settings); err != nil {
		return ProjectRef{}, err
	}
	_, inline := settings["project_template"].(map[string]any)
	if len(g.projects.definitions) > 0 || inline {
		return ProjectRef{}, nil
	}
	if err := g.checkParallelWorkdir(context.ComponentPath, info.ComponentSection); err != nil {
		return ProjectRef{}, err
	}
	return ProjectRef{generator: g, index: len(g.output.Projects) - 1}, nil
}

// AddManifest adds watches for another equivalent deployment's source to a built-in project.
func (project ProjectRef) AddManifest(file string, imports []string) error {
	defer perf.Track(nil, "atlantis.ProjectRef.AddManifest")()

	g := project.generator
	if g == nil {
		return nil
	}
	paths, err := g.paths.watchManifests(file, imports)
	if err != nil {
		return err
	}
	p := &g.output.Projects[project.index]
	paths = append(paths, p.Autoplan.WhenModified...)
	slices.Sort(paths)
	p.Autoplan.WhenModified = slices.Compact(paths)
	return nil
}

func (g *Generator) projectContext(info *schema.ConfigAndStacksInfo) (*schema.Context, error) {
	physical := info.BaseComponentPath
	if physical == "" {
		physical = info.ComponentFromArg
	}
	// A stack-level `components.terraform.base_path` places the component under its track folder.
	folder, err := basepath.Folder(g.config, info.ComponentSection, filepath.FromSlash(physical))
	if err != nil {
		return nil, err
	}
	context := info.Context
	componentPath, err := g.paths.relativeToRepository(filepath.Join(g.paths.terraformDir, folder))
	if err != nil {
		return nil, err
	}
	context.ComponentPath = componentPath
	context.Component = strings.ReplaceAll(info.ComponentFromArg, "/", "-")
	context.Workspace = info.TerraformWorkspace
	context.TerraformWorkspace = info.TerraformWorkspace
	context.Stack = info.ContextPrefix
	return &context, nil
}

func (g *Generator) addProject(file, name string, context *schema.Context, imports []string, settings map[string]any) error {
	repo, err := g.configs.resolve(settings)
	if err != nil {
		return err
	}
	repo, err = normalizeAtlantisRepoConfig(repo)
	if err != nil {
		return err
	}
	if g.repo != nil && !reflect.DeepEqual(g.repo, repo) {
		return fmt.Errorf("%w: selected deployments require different repository templates; use --config-template to select one", errUtils.ErrAtlantisRepositoryConfig)
	}
	g.repo = repo
	template, err := g.projects.resolve(settings)
	if err != nil {
		return err
	}
	source := fmt.Sprintf("%s in %s (%s)", name, context.Stack, file)
	if template != nil {
		project := renderProjectTemplate(template, context)
		local, _ := settings["workflow_templates"].(map[string]any)
		workflow, ok := local[project.Workflow]
		if !ok {
			workflow = g.config.Integrations.Atlantis.WorkflowTemplates[project.Workflow]
		}
		if g.projects.selected != "" {
			workflow, err = workflowWithProjectSelection(project.Workflow, workflow, ProjectTemplateEnv, g.projects.selected)
			if err != nil {
				return err
			}
		}
		return g.recordProject(&project, workflow, source)
	}
	project, err := g.defaultProject(context, file, imports)
	if err != nil {
		return err
	}
	args, err := g.configArguments()
	if err != nil {
		return err
	}
	return g.recordProject(&project, atlantisWorkflow(args...), source)
}

// ProjectTemplateEnv carries an explicit generator selection into Atlantis steps.
const ProjectTemplateEnv = "ATMOS_ATLANTIS_PROJECT_TEMPLATE"

// DefaultProjectTemplateEnv carries a shared interactive choice without
// overriding the component's own template.
const DefaultProjectTemplateEnv = "ATMOS_ATLANTIS_DEFAULT_PROJECT_TEMPLATE"

func (g *Generator) bindInferredProjectTemplate() error {
	if g.projects.selected != "" || g.projects.inferred == "" || len(g.projects.definitions) < 2 {
		return nil
	}
	for name, workflow := range g.output.Workflows {
		updated, err := workflowWithProjectSelection(name, workflow, DefaultProjectTemplateEnv, g.projects.inferred)
		if err != nil {
			return err
		}
		g.output.Workflows[name] = updated
	}
	return nil
}

func workflowWithProjectSelection(name string, workflow any, variable, template string) (any, error) {
	if workflow == nil {
		// Server-side workflow definitions can supply ProjectTemplateEnv themselves.
		return nil, nil
	}
	definition, ok := workflow.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: workflow %q must be a mapping", errUtils.ErrAtlantisRepositoryConfig, name)
	}
	result := maps.Clone(definition)
	for _, action := range []string{"plan", "apply"} {
		if stage, exists := definition[action]; exists {
			updated, err := workflowStageWithProjectSelection(stage, variable, template)
			if err != nil {
				return nil, fmt.Errorf("workflow %q %s: %w", name, action, err)
			}
			result[action] = updated
		}
	}
	return result, nil
}

func workflowStageWithProjectSelection(stage any, variable, template string) (map[string]any, error) {
	definition, ok := stage.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: workflow stage must be a mapping", errUtils.ErrAtlantisRepositoryConfig)
	}
	steps, ok := definition["steps"].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: workflow stage steps must be a list", errUtils.ErrAtlantisRepositoryConfig)
	}
	selection := map[string]any{"env": map[string]any{"name": variable, "value": template}}
	result := maps.Clone(definition)
	result["steps"] = append([]any{selection}, steps...)
	return result, nil
}

func (g *Generator) recordProject(project *schema.AtlantisProjectConfig, workflow any, source string) error {
	if other, exists := g.deployments[project.Name]; exists && project.Name != "" {
		return fmt.Errorf("%w: %q is generated by both %s and %s; give the projects unique names", errUtils.ErrAtlantisProjectConflict, project.Name, other, source)
	}
	workspace := project.Workspace
	if workspace == "" {
		workspace = cfg.TerraformDefaultWorkspace
	}
	location := [2]string{filepath.ToSlash(filepath.Clean("./" + project.Dir)), workspace}
	if other, exists := g.projectLocations[location]; exists && (other == "" || project.Name == "") {
		return fmt.Errorf("%w: projects sharing dir %q and workspace %q must each have a unique name", errUtils.ErrAtlantisProjectConflict, project.Dir, project.Workspace)
	}
	g.projectLocations[location] = project.Name
	if err := g.addWorkflow(project.Workflow, workflow, source); err != nil {
		return err
	}
	g.deployments[project.Name] = source
	g.output.Projects = append(g.output.Projects, *project)
	return nil
}

func (g *Generator) addWorkflow(name string, workflow any, source string) error {
	// A reference may be satisfied by another project or by the Atlantis server.
	if name == "" || workflow == nil {
		return nil
	}
	if other, seen := g.workflowSources[name]; seen && !reflect.DeepEqual(g.output.Workflows[name], workflow) {
		return fmt.Errorf("%w: %q has different definitions in %s and %s", errUtils.ErrAtlantisWorkflowConflict, name, other, source)
	}
	g.workflowSources[name] = source
	g.output.Workflows[name] = workflow
	return nil
}

var atlantisNameSeparator = regexp.MustCompile(`[^a-z0-9_.-]+`)

func renderProjectTemplate(template *schema.AtlantisProjectConfig, context *schema.Context) schema.AtlantisProjectConfig {
	return renderAtlantisTemplate(template, func(s string) string {
		return cfg.ReplaceContextTokens(context, strings.ReplaceAll(s, "{stack}", context.Stack))
	})
}

func (g *Generator) defaultIdentity(context *schema.Context) (schema.AtlantisProjectConfig, error) {
	name := atlantisNameSeparator.ReplaceAllString(strings.ToLower(context.Stack+"-"+context.Component), "-")
	dir, err := g.paths.relativeToRepository(g.paths.commandDir)
	if err != nil {
		return schema.AtlantisProjectConfig{}, err
	}
	return schema.AtlantisProjectConfig{Name: name, Workspace: context.Workspace, Workflow: "atmos", Dir: dir}, nil
}

func (g *Generator) defaultProject(context *schema.Context, file string, imports []string) (schema.AtlantisProjectConfig, error) {
	project, err := g.defaultIdentity(context)
	if err != nil {
		return schema.AtlantisProjectConfig{}, err
	}
	patterns, err := g.paths.watchPaths(context.ComponentPath, file, imports)
	if err != nil {
		return schema.AtlantisProjectConfig{}, err
	}
	project.Autoplan = schema.AtlantisProjectAutoplanConfig{Enabled: true, WhenModified: patterns}
	project.ApplyRequirements = []string{"approved"}
	return project, nil
}

// Built-in workflow commands run in project.dir in a different checkout. Replay
// explicit config selections in merge order, relative to that directory.
func (g *Generator) configArguments() ([]string, error) {
	var args []string
	for _, selection := range []struct {
		flag  string
		paths []string
	}{
		{"--config", g.config.CLIConfigSources.SelectedFiles},
		{"--config-path", g.config.CLIConfigSources.SelectedDirs},
	} {
		for _, path := range selection.paths {
			argument, err := g.paths.configArgument(selection.flag, path)
			if err != nil {
				return nil, err
			}
			args = append(args, argument)
		}
	}
	return args, nil
}

func (p *atlantisPaths) configArgument(flag, path string) (string, error) {
	relative, _, err := p.configPath(path)
	if err != nil {
		return "", err
	}
	var value strings.Builder
	if err := csv.NewWriter(&value).WriteAll([][]string{{relative}}); err != nil {
		return "", fmt.Errorf("%w: encoding %s: %w", errUtils.ErrAtlantisRepositoryConfig, flag, err)
	}
	return shellescape.Quote(flag + "=" + strings.TrimSuffix(value.String(), "\n")), nil
}

func atlantisWorkflow(configArgs ...string) map[string]any {
	suffix := ""
	if len(configArgs) > 0 {
		suffix = " " + strings.Join(configArgs, " ")
	}
	run := func(command string) map[string]any {
		return map[string]any{"steps": []any{map[string]any{"run": command}}}
	}
	return map[string]any{
		"plan":  run("atmos terraform plan" + suffix),
		"apply": run("atmos terraform apply" + suffix),
	}
}
