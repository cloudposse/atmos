package exec

import (
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Atmos accepts identical component definitions contributed by multiple top-level manifests.
// Keep one project and retain all manifest watches for the built-in workflow.
type atlantisDeployment struct {
	file    string
	section map[string]any
	project int
	builtIn bool
}

type atlantisGenerator struct {
	config           *schema.AtmosConfiguration
	paths            atlantisPaths
	opts             *atlantisGenerationOptions
	configs          atlantisTemplates[schema.AtlantisRepoConfig]
	projects         atlantisTemplates[schema.AtlantisProjectConfig]
	repo             *schema.AtlantisRepoConfig
	deployments      map[string]string
	sharedDirs       map[string]bool
	workflowSources  map[string]string
	projectLocations map[[2]string]string
	targets          map[[2]string]atlantisDeployment
	output           schema.AtlantisConfigOutput
}

func generateAtlantisProjects(config *schema.AtmosConfiguration, paths atlantisPaths, opts *atlantisGenerationOptions, stacks map[string]any) (*schema.AtlantisConfigOutput, error) {
	integration := config.Integrations.Atlantis
	gen := atlantisGenerator{
		config:           config,
		paths:            paths,
		opts:             opts,
		configs:          atlantisTemplates[schema.AtlantisRepoConfig]{kind: "config", definitions: integration.ConfigTemplates, selected: opts.configTemplate, choose: opts.chooseTemplate},
		projects:         atlantisTemplates[schema.AtlantisProjectConfig]{kind: "project", definitions: integration.ProjectTemplates, selected: opts.projectTemplate, choose: opts.chooseTemplate},
		deployments:      map[string]string{},
		workflowSources:  map[string]string{},
		sharedDirs:       map[string]bool{},
		projectLocations: map[[2]string]string{},
		targets:          map[[2]string]atlantisDeployment{},
		output:           schema.AtlantisConfigOutput{Version: 3, Projects: []schema.AtlantisProjectConfig{}, Workflows: map[string]any{}},
	}
	if err := gen.selectExplicitTemplates(); err != nil {
		return nil, err
	}
	for _, file := range u.StringKeysFromMap(stacks) {
		stack, _ := stacks[file].(map[string]any)
		components, _ := stack[cfg.ComponentsSectionName].(map[string]any)
		terraform, _ := components["terraform"].(map[string]any)
		for _, name := range u.StringKeysFromMap(terraform) {
			section, _ := terraform[name].(map[string]any)
			if section == nil || (len(opts.components) > 0 && !slices.Contains(opts.components, name)) {
				continue
			}
			if err := gen.addComponent(file, name, stack, section); err != nil {
				return nil, fmt.Errorf("generating Atlantis project for component %q in stack file %q: %w", name, file, err)
			}
		}
	}
	if gen.repo != nil {
		gen.applyRepoSettings()
	}
	if len(gen.output.Projects) == 0 {
		gen.output.Autodiscover = &schema.AtlantisAutodiscover{Mode: "disabled"}
	}
	return &gen.output, nil
}

func (g *atlantisGenerator) checkParallelWorkdir(dir string, deployment atlantisDeployment) error {
	if !deployment.builtIn || (!g.repo.ParallelPlan && !g.repo.ParallelApply) || provWorkdir.IsWorkdirEnabled(deployment.section) {
		return nil
	}
	if g.sharedDirs[dir] {
		return fmt.Errorf("%w: parallel Atlantis operations share Terraform directory %q; enable provision.workdir.enabled on the deployments or disable parallel_plan and parallel_apply", errUtils.ErrAtlantisRepositoryConfig, dir)
	}
	g.sharedDirs[dir] = true
	return nil
}

func (g *atlantisGenerator) selectExplicitTemplates() error {
	if g.opts.configTemplate != "" {
		repo, err := g.configs.lookup(g.opts.configTemplate)
		if err != nil {
			return err
		}
		g.repo, err = normalizeAtlantisRepoConfig(repo)
		if err != nil {
			return err
		}
	}
	if g.opts.projectTemplate != "" {
		_, err := g.projects.lookup(g.opts.projectTemplate)
		return err
	}
	return nil
}

func (g *atlantisGenerator) applyRepoSettings() {
	g.output.Version = *g.repo.Version
	g.output.Automerge = g.repo.Automerge
	g.output.DeleteSourceBranchOnMerge = g.repo.DeleteSourceBranchOnMerge
	g.output.ParallelPlan = g.repo.ParallelPlan
	g.output.ParallelApply = g.repo.ParallelApply
	g.output.AllowedRegexpPrefixes = g.repo.AllowedRegexpPrefixes
}

func (g *atlantisGenerator) addComponent(file, name string, stack, section map[string]any) error {
	meta := component.ProcessMetadata(name, section)
	if meta.Abstract || !meta.Enabled {
		return nil
	}
	settings, _ := section[cfg.SettingsSectionName].(map[string]any)
	vars, _ := section[cfg.VarsSectionName].(map[string]any)
	backend, _ := section[cfg.BackendTypeSectionName].(string)
	info := schema.ConfigAndStacksInfo{
		ComponentFromArg:         name,
		Stack:                    file,
		StackManifestName:        getStackManifestName(stack),
		ComponentSection:         section,
		ComponentMetadataSection: meta.Fields,
		ComponentSettingsSection: settings,
		ComponentVarsSection:     vars,
		BaseComponentPath:        meta.BaseComponent,
		ComponentBackendType:     backend,
	}
	if err := processStackContextPrefix(g.config, &info, file, info.StackManifestName); err != nil {
		return err
	}
	selected, err := g.selected(&info)
	if err != nil || !selected {
		return err
	}
	logical := info.ContextPrefix
	target := [2]string{logical, name}
	imports, _ := stack["imports"].([]string)
	if previous, seen := g.targets[target]; seen {
		return g.mergeDeployment(previous, &info, imports)
	}
	context, err := g.projectContext(&info)
	if err != nil {
		return err
	}
	atlantis, _ := settings["atlantis"].(map[string]any)
	if err := g.addProject(file, name, context, imports, atlantis); err != nil {
		return err
	}
	_, inline := atlantis["project_template"].(map[string]any)
	deployment := atlantisDeployment{file: file, section: section, project: len(g.output.Projects) - 1, builtIn: len(g.projects.definitions) == 0 && !inline}
	g.targets[target] = deployment
	return g.checkParallelWorkdir(context.ComponentPath, deployment)
}

func (g *atlantisGenerator) projectContext(info *schema.ConfigAndStacksInfo) (*schema.Context, error) {
	workspace, err := NamingResolver().BuildTerraformWorkspace(g.config, info)
	if err != nil {
		return nil, err
	}
	physical := info.BaseComponentPath
	if physical == "" {
		physical = info.ComponentFromArg
	}
	context := info.Context
	context.ComponentPath, err = g.paths.relativeToRepository(filepath.Join(g.paths.terraformDir, filepath.FromSlash(physical)))
	if err != nil {
		return nil, err
	}
	context.Component = strings.ReplaceAll(info.ComponentFromArg, "/", "-")
	context.Workspace = workspace
	context.TerraformWorkspace = workspace
	context.Stack = info.ContextPrefix
	return &context, nil
}

func (g *atlantisGenerator) mergeDeployment(previous atlantisDeployment, info *schema.ConfigAndStacksInfo, imports []string) error {
	if !componentConfigsEqual([]map[string]any{previous.section, info.ComponentSection}) {
		return fmt.Errorf("%w: component %q belongs to logical stack %q in both %s and %s with different settings", errUtils.ErrAtlantisProjectConflict, info.ComponentFromArg, info.ContextPrefix, previous.file, info.Stack)
	}
	if previous.builtIn {
		project := &g.output.Projects[previous.project]
		paths, err := g.paths.watchManifests(info.Stack, imports)
		if err != nil {
			return err
		}
		paths = append(paths, project.Autoplan.WhenModified...)
		slices.Sort(paths)
		project.Autoplan.WhenModified = slices.Compact(paths)
	}
	return nil
}

func (g *atlantisGenerator) selected(info *schema.ConfigAndStacksInfo) (bool, error) {
	logical, name, file := info.ContextPrefix, info.ComponentFromArg, info.Stack
	if len(g.opts.stacks) > 0 && !slices.Contains(g.opts.stacks, file) && !slices.Contains(g.opts.stacks, logical) {
		return false, nil
	}
	if g.opts.affectedProjects != nil && !g.opts.affectedProjects[[2]string{logical, name}] && !g.opts.affectedProjects[[2]string{file, name}] {
		return false, nil
	}
	if g.opts.selectors.hasSelectors() {
		left, right := tags.TemplateDelims(g.config.Templates.Settings.Delimiters)
		matches, decidable := inScopeByTagsAndLabelsWithContext(info.ComponentMetadataSection, info.ComponentSection, g.opts.selectors.Tags, g.opts.selectors.Labels, left, right)
		if !decidable {
			return false, fmt.Errorf("%w: component selector metadata cannot be resolved statically", errUtils.ErrAtlantisRepositoryConfig)
		}
		if !matches {
			return false, nil
		}
	}
	return true, nil
}

func (g *atlantisGenerator) addProject(file, name string, context *schema.Context, imports []string, settings map[string]any) error {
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
	var project schema.AtlantisProjectConfig
	var workflow any
	if template == nil {
		project, err = g.defaultProject(context, file, imports)
		if err != nil {
			return err
		}
		workflow = atlantisWorkflow(name, context.Stack)
	} else {
		project = renderAtlantisTemplate(template, func(s string) string {
			return cfg.ReplaceContextTokens(context, strings.ReplaceAll(s, "{stack}", context.Stack))
		})
		local, _ := settings["workflow_templates"].(map[string]any)
		var ok bool
		if workflow, ok = local[project.Workflow]; !ok {
			workflow = g.config.Integrations.Atlantis.WorkflowTemplates[project.Workflow]
		}
	}
	return g.recordProject(&project, workflow, fmt.Sprintf("%s in %s (%s)", name, context.Stack, file))
}

func (g *atlantisGenerator) recordProject(project *schema.AtlantisProjectConfig, workflow any, source string) error {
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

func (g *atlantisGenerator) addWorkflow(name string, workflow any, source string) error {
	if name == "" {
		return nil
	}
	if other, seen := g.workflowSources[name]; seen && !reflect.DeepEqual(g.output.Workflows[name], workflow) {
		return fmt.Errorf("%w: %q has different definitions in %s and %s", errUtils.ErrAtlantisWorkflowConflict, name, other, source)
	}
	g.workflowSources[name] = source
	// A custom project may reference a workflow supplied by the Atlantis server.
	if workflow != nil {
		g.output.Workflows[name] = workflow
	}
	return nil
}

var atlantisNameSeparator = regexp.MustCompile(`[^a-z0-9_.-]+`)

func (g *atlantisGenerator) defaultProject(context *schema.Context, file string, imports []string) (schema.AtlantisProjectConfig, error) {
	name := atlantisNameSeparator.ReplaceAllString(strings.ToLower(context.Stack+"-"+context.Component), "-")
	dir, err := g.paths.relativeToRepository(g.paths.commandDir)
	if err != nil {
		return schema.AtlantisProjectConfig{}, err
	}
	patterns, err := g.paths.watchPaths(context.ComponentPath, file, imports)
	if err != nil {
		return schema.AtlantisProjectConfig{}, err
	}
	return schema.AtlantisProjectConfig{
		Name: name, Workspace: context.Workspace, Workflow: name, Dir: dir,
		Autoplan: schema.AtlantisProjectAutoplanConfig{Enabled: true, WhenModified: patterns}, ApplyRequirements: []string{"approved"},
	}, nil
}

func atlantisWorkflow(component, stack string) map[string]any {
	target := shellescape.Quote(component) + " -s " + shellescape.Quote(stack)
	run := func(command string) map[string]any {
		return map[string]any{"steps": []any{map[string]any{"run": command}}}
	}
	return map[string]any{
		"plan":  run("atmos terraform plan " + target + ` -input=false -out="$PLANFILE"`),
		"apply": run("atmos terraform apply " + target + ` --planfile "$PLANFILE"`),
	}
}
