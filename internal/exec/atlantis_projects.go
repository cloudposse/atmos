package exec

import (
	"fmt"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

type atlantisGenerationOptions struct {
	templates          atlantis.TemplateOptions
	stacks, components []string
	selectors          AffectedFilter
	affectedProjects   map[[2]string]bool
}

type atlantisDiscovery struct {
	config    *schema.AtmosConfiguration
	options   *atlantisGenerationOptions
	generator *atlantis.Generator
	sources   map[[2]string]atlantisSource
}

// Each logical deployment has one project, even when multiple stack files contribute it.
type atlantisSource struct {
	file    string
	section map[string]any
	project atlantis.ProjectRef
}

func generateAtlantisProjects(config *schema.AtmosConfiguration, outputPath string, opts *atlantisGenerationOptions, stacks map[string]any) (*schema.AtlantisConfigOutput, error) {
	gen, err := atlantis.NewGenerator(config, outputPath, opts.templates)
	if err != nil {
		return nil, err
	}
	discovery := atlantisDiscovery{
		config:    config,
		options:   opts,
		generator: gen,
		sources:   make(map[[2]string]atlantisSource),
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
			if err := discovery.addComponent(file, name, stack, section); err != nil {
				return nil, fmt.Errorf("generating Atlantis project for component %q in stack file %q: %w", name, file, err)
			}
		}
	}
	return gen.RepoConfig(), nil
}

func (d *atlantisDiscovery) addComponent(file, name string, stack, section map[string]any) error {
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
	if err := processStackContextPrefix(d.config, &info, file, info.StackManifestName); err != nil {
		return err
	}
	selected, err := d.options.selected(d.config, &info)
	if err != nil || !selected {
		return err
	}
	target := [2]string{info.ContextPrefix, name}
	imports, _ := stack["imports"].([]string)
	if prev, ok := d.sources[target]; ok {
		if !componentConfigsEqual([]map[string]any{prev.section, section}) {
			return fmt.Errorf("%w: component %q belongs to logical stack %q in both %s and %s with different settings", errUtils.ErrAtlantisProjectConflict, name, info.ContextPrefix, prev.file, file)
		}
		return prev.project.AddManifest(file, imports)
	}
	info.TerraformWorkspace, err = NamingResolver().BuildTerraformWorkspace(d.config, &info)
	if err != nil {
		return err
	}
	project, err := d.generator.AddProject(&info, imports)
	if err != nil {
		return err
	}
	d.sources[target] = atlantisSource{file: file, section: section, project: project}
	return nil
}

func (opts *atlantisGenerationOptions) selected(config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (bool, error) {
	logical, name, file := info.ContextPrefix, info.ComponentFromArg, info.Stack
	if len(opts.stacks) > 0 && !slices.Contains(opts.stacks, file) && !slices.Contains(opts.stacks, logical) {
		return false, nil
	}
	if opts.affectedProjects != nil && !opts.affectedProjects[[2]string{logical, name}] {
		return false, nil
	}
	if opts.selectors.hasSelectors() {
		left, right := tags.TemplateDelims(config.Templates.Settings.Delimiters)
		matches, decidable := inScopeByTagsAndLabelsWithContext(info.ComponentMetadataSection, info.ComponentSection, opts.selectors.Tags, opts.selectors.Labels, left, right)
		if !decidable {
			return false, fmt.Errorf("%w: component selector metadata cannot be resolved statically", errUtils.ErrAtlantisRepositoryConfig)
		}
		if !matches {
			return false, nil
		}
	}
	return true, nil
}
