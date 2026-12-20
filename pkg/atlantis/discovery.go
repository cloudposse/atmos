package atlantis

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/naming"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Options scopes the deployments and templates used to generate a repository configuration.
type Options struct {
	Templates          TemplateOptions
	Stacks, Components []string
	Selectors          tags.Selector
	AffectedProjects   map[[2]string]bool
}

type discovery struct {
	selection *Project
	naming    naming.Resolver
	config    *schema.AtmosConfiguration
	options   *Options
	generator *Generator
	sources   map[[2]string]source
}

// Each logical deployment has one project, even when multiple stack files contribute it.
type source struct {
	file    string
	section map[string]any
	project ProjectRef
}

// Generate renders the selected Terraform deployments in resolved stack manifests.
func Generate(config *schema.AtmosConfiguration, outputPath string, opts *Options, stacks map[string]any, resolver naming.Resolver) (*schema.AtlantisConfigOutput, error) {
	defer perf.Track(config, "atlantis.Generate")()

	d, err := discover(config, outputPath, stacks, resolver, discoveryFilter{options: opts})
	if err != nil {
		return nil, err
	}
	if err := d.linkProjects(); err != nil {
		return nil, err
	}
	if err := d.generator.bindInferredProjectTemplate(); err != nil {
		return nil, err
	}
	if err := d.bindGenerationScope(); err != nil {
		return nil, err
	}
	return d.generator.RepoConfig(), nil
}

// Project identifies the Atlantis run step within its repository.
type Project struct{ Name, Dir, Workspace, Template, DefaultTemplate, Scope string }

// ResolveProject uses the original deployment keys because normalized names are not reversible.
func ResolveProject(config *schema.AtmosConfiguration, stacks map[string]any, resolver naming.Resolver, selected *Project) (componentName, stack string, err error) {
	defer perf.Track(config, "atlantis.ResolveProject")()
	if selected == nil {
		return "", "", fmt.Errorf("%w: missing Atlantis project identity", errUtils.ErrAtlantisRepositoryConfig)
	}
	options, err := projectLookupOptions(selected)
	if err != nil {
		return "", "", err
	}
	d, err := discover(config, config.Integrations.Atlantis.Path, stacks, resolver, discoveryFilter{project: selected, options: options})
	if err != nil {
		return "", "", err
	}
	if len(d.sources) > 1 {
		return "", "", fmt.Errorf("%w: ambiguous Atlantis project %q", errUtils.ErrAtlantisProjectConflict, selected.Name)
	}
	for key := range d.sources {
		return key[1], key[0], nil
	}
	return "", "", fmt.Errorf("%w: no deployment matches Atlantis project %q in %q with workspace %q", errUtils.ErrAtlantisRepositoryConfig, selected.Name, selected.Dir, selected.Workspace)
}

// ProjectScopeEnv carries the exact deployment set selected during generation.
const ProjectScopeEnv = "ATMOS_ATLANTIS_PROJECT_SCOPE"

func (d *discovery) bindGenerationScope() error {
	opts := d.options
	if len(opts.Stacks)+len(opts.Components)+len(opts.Selectors.Tags)+len(opts.Selectors.Labels) == 0 && opts.AffectedProjects == nil {
		return nil
	}
	keys := slices.SortedFunc(maps.Keys(d.sources), func(a, b [2]string) int {
		return slices.Compare(a[:], b[:])
	})
	scope, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	for name, workflow := range d.generator.output.Workflows {
		updated, err := workflowWithProjectSelection(name, workflow, ProjectScopeEnv, string(scope))
		if err != nil {
			return err
		}
		d.generator.output.Workflows[name] = updated
	}
	return nil
}

func projectLookupOptions(selected *Project) (*Options, error) {
	options := &Options{Templates: TemplateOptions{ProjectTemplate: selected.Template}}
	if selected.Scope == "" {
		return options, nil
	}
	var keys [][]string
	if err := json.Unmarshal([]byte(selected.Scope), &keys); err != nil || keys == nil {
		return nil, fmt.Errorf("%w: invalid Atlantis project scope", errUtils.ErrAtlantisRepositoryConfig)
	}
	options.AffectedProjects = make(map[[2]string]bool, len(keys))
	for _, key := range keys {
		if len(key) != 2 || key[0] == "" || key[1] == "" {
			return nil, fmt.Errorf("%w: invalid Atlantis deployment in project scope", errUtils.ErrAtlantisRepositoryConfig)
		}
		options.AffectedProjects[[2]string{key[0], key[1]}] = true
	}
	return options, nil
}

type discoveryFilter struct {
	options *Options
	project *Project
}

func discover(config *schema.AtmosConfiguration, outputPath string, stacks map[string]any, resolver naming.Resolver, filter discoveryFilter) (*discovery, error) {
	opts, selection := filter.options, filter.project
	if opts == nil {
		opts = &Options{}
	}
	gen, err := NewGenerator(config, outputPath, opts.Templates)
	if err != nil {
		return nil, err
	}
	if selection != nil {
		gen.projects.inferred = selection.DefaultTemplate
	}
	d := discovery{
		selection: selection,
		naming:    resolver,
		config:    config,
		options:   opts,
		generator: gen,
		sources:   make(map[[2]string]source),
	}
	for _, file := range u.StringKeysFromMap(stacks) {
		stack, _ := stacks[file].(map[string]any)
		components, _ := stack[cfg.ComponentsSectionName].(map[string]any)
		terraform, _ := components[cfg.TerraformComponentType].(map[string]any)
		for _, name := range u.StringKeysFromMap(terraform) {
			section, _ := terraform[name].(map[string]any)
			if section == nil || (len(opts.Components) > 0 && !slices.Contains(opts.Components, name)) {
				continue
			}
			if err := d.addComponent(file, name, stack, section); err != nil {
				return nil, fmt.Errorf("generating Atlantis project for component %q in stack file %q: %w", name, file, err)
			}
		}
	}
	return &d, nil
}

func (d *discovery) addComponent(file, name string, stack, section map[string]any) error {
	meta := component.ProcessMetadata(name, section)
	if meta.Abstract || !meta.Enabled {
		return nil
	}
	settings, _ := section[cfg.SettingsSectionName].(map[string]any)
	vars, _ := section[cfg.VarsSectionName].(map[string]any)
	backend, _ := section[cfg.BackendTypeSectionName].(string)
	manifestName, _ := stack[cfg.NameSectionName].(string)
	info := schema.ConfigAndStacksInfo{
		ComponentFromArg:         name,
		Stack:                    file,
		StackManifestName:        manifestName,
		ComponentSection:         section,
		ComponentMetadataSection: meta.Fields,
		ComponentSettingsSection: settings,
		ComponentVarsSection:     vars,
		BaseComponentPath:        meta.BaseComponent,
		ComponentBackendType:     backend,
	}
	if err := d.naming.ProcessStackContextPrefix(d.config, &info, file, info.StackManifestName); err != nil {
		return err
	}
	selected, err := d.options.selected(d.config, &info)
	if err != nil || !selected {
		return err
	}
	target := [2]string{info.ContextPrefix, name}
	imports, _ := stack["imports"].([]string)
	if prev, ok := d.sources[target]; ok {
		if !component.ConfigsEqual([]map[string]any{prev.section, section}) {
			return fmt.Errorf("%w: component %q belongs to logical stack %q in both %s and %s with different settings", errUtils.ErrAtlantisProjectConflict, name, info.ContextPrefix, prev.file, file)
		}
		if d.selection != nil {
			return nil
		}
		return prev.project.AddManifest(file, imports)
	}
	info.TerraformWorkspace, err = d.naming.BuildTerraformWorkspace(d.config, &info)
	if err != nil {
		return err
	}
	if d.selection != nil {
		return d.matchProject(&info, target)
	}
	project, err := d.generator.AddProject(&info, imports)
	if err != nil {
		return err
	}
	d.sources[target] = source{file: file, section: section, project: project}
	return nil
}

// Match only routing fields. Repository-wide workflow and workdir constraints
// apply to the set selected during generation, which can be a subset of stacks.
func (d *discovery) matchProject(info *schema.ConfigAndStacksInfo, target [2]string) error {
	g := d.generator
	ctx, err := g.projectContext(info)
	if err != nil {
		return err
	}
	settings, _ := info.ComponentSettingsSection["atlantis"].(map[string]any)
	if d.matchesConfiguredTemplate(ctx, settings) {
		d.sources[target] = source{file: info.Stack, section: info.ComponentSection}
		return nil
	}
	_, inline := settings["project_template"].(map[string]any)
	name, _ := settings["project_template_name"].(string)
	if d.skipDefaultLookup(inline, name) {
		return nil
	}
	template, err := g.projects.resolve(settings)
	if err != nil {
		return err
	}
	var p schema.AtlantisProjectConfig
	if template != nil {
		p = renderProjectTemplate(template, ctx)
	} else {
		p, err = g.defaultIdentity(ctx)
		if err != nil {
			return err
		}
	}
	if d.matchesIdentity(&p) {
		d.sources[target] = source{file: info.Stack, section: info.ComponentSection}
	}
	return nil
}

func (d *discovery) skipDefaultLookup(inline bool, name string) bool {
	return d.selection.Template == "" && d.selection.DefaultTemplate == "" && len(d.generator.projects.definitions) > 0 && !inline && name == ""
}

func (d *discovery) matchesConfiguredTemplate(ctx *schema.Context, settings map[string]any) bool {
	_, inline := settings["project_template"].(map[string]any)
	name, _ := settings["project_template_name"].(string)
	if d.selection.Template != "" || d.selection.DefaultTemplate != "" || inline || name != "" {
		return false
	}
	// Generation can explicitly select any configured project template.
	// Match identities without inferring a single global default at runtime.
	for key := range d.generator.projects.definitions {
		template := d.generator.projects.definitions[key]
		candidate := renderProjectTemplate(&template, ctx)
		if d.matchesIdentity(&candidate) {
			return true
		}
	}
	return false
}

func (d *discovery) matchesIdentity(p *schema.AtlantisProjectConfig) bool {
	if p.Workspace == "" {
		p.Workspace = cfg.TerraformDefaultWorkspace
	}
	selected := d.selection
	return p.Name == selected.Name && path.Clean(p.Dir) == path.Clean(selected.Dir) && p.Workspace == selected.Workspace
}

func (opts *Options) selected(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (bool, error) {
	logical, name, file := info.ContextPrefix, info.ComponentFromArg, info.Stack
	if len(opts.Stacks) > 0 && !slices.Contains(opts.Stacks, file) && !slices.Contains(opts.Stacks, logical) {
		return false, nil
	}
	if opts.AffectedProjects != nil && !opts.AffectedProjects[[2]string{logical, name}] {
		return false, nil
	}
	if len(opts.Selectors.Tags) > 0 || len(opts.Selectors.Labels) > 0 {
		left, right := tags.TemplateDelims(config.Templates.Settings.Delimiters)
		matches, decidable := opts.Selectors.MatchComponent(info.ComponentMetadataSection, info.ComponentSection, left, right)
		if !decidable {
			return false, fmt.Errorf("%w: component selector metadata cannot be resolved statically", errUtils.ErrAtlantisRepositoryConfig)
		}
		if !matches {
			return false, nil
		}
	}
	return true, nil
}

// AffectedProjects preserves the logical stack/component pairs of affected Terraform deployments.
func AffectedProjects(affected []schema.Affected) map[[2]string]bool {
	defer perf.Track(nil, "atlantis.AffectedProjects")()

	projects := make(map[[2]string]bool)
	for i := range affected {
		deployment := &affected[i]
		if deployment.ComponentType == cfg.TerraformComponentType {
			projects[[2]string{deployment.Stack, deployment.Component}] = true
		}
	}
	return projects
}
