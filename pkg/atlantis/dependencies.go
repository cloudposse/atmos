package atlantis

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
)

// Resolve edges after discovery so manifest order cannot affect project names.
func (d *discovery) linkProjects() error {
	projects := d.generator.output.Projects
	byName := make(map[string]*schema.AtlantisProjectConfig)
	for key, src := range d.sources {
		if src.project.generator == nil {
			continue
		}
		p := &projects[src.project.index]
		byName[p.Name] = p
		section, _ := src.section[cfg.DependenciesSectionName].(map[string]any)
		if section == nil {
			continue
		}
		if err := d.addDependencies(p, key[0], section, src.section); err != nil {
			return fmt.Errorf("%w: project %q: %w", errUtils.ErrAtlantisRepositoryConfig, p.Name, err)
		}
	}
	for _, p := range byName {
		if len(p.DependsOn) > 0 {
			if err := orderProject(p, byName); err != nil {
				return err
			}
		}
	}
	return nil
}

// A negative group marks the active DFS path. Independent projects keep the default group zero.
func orderProject(p *schema.AtlantisProjectConfig, projects map[string]*schema.AtlantisProjectConfig) error {
	if p.ExecutionOrderGroup < 0 {
		return fmt.Errorf("%w: dependency cycle at %q", errUtils.ErrAtlantisProjectConflict, p.Name)
	}
	if p.ExecutionOrderGroup > 0 || len(p.DependsOn) == 0 {
		return nil
	}
	p.ExecutionOrderGroup = -1
	group := 0
	for _, name := range p.DependsOn {
		upstream := projects[name]
		if err := orderProject(upstream, projects); err != nil {
			return err
		}
		group = max(group, upstream.ExecutionOrderGroup+1)
	}
	p.ExecutionOrderGroup = group
	return nil
}

func (d *discovery) dependencyStack(raw, fallback string, data map[string]any) (string, error) {
	if raw == "" {
		return fallback, nil
	}
	left, right := tags.TemplateDelims(d.config.Templates.Settings.Delimiters)
	if !tags.SelectorUnresolved(raw, left) {
		return raw, nil
	}
	resolved, ok := tags.ResolveSelectorValue(raw, data, left, right)
	stack, _ := resolved.(string)
	if !ok || stack == "" || tags.SelectorUnresolved(stack, left) {
		return "", fmt.Errorf("%w: cannot resolve dependency stack %q", errUtils.ErrDependencyResolution, raw)
	}
	return stack, nil
}

func (d *discovery) addDependencies(p *schema.AtlantisProjectConfig, stack string, section, data map[string]any) error {
	deps, err := schema.ParseComponentDependencies(section, cfg.TerraformComponentType, stack)
	if err != nil {
		return err
	}
	for i := range deps {
		dep := &deps[i]
		if dep.Kind != "" && dep.Kind != cfg.TerraformComponentType {
			continue
		}
		target, err := d.dependencyStack(dep.Stack, stack, data)
		if err != nil {
			return err
		}
		ref := d.sources[[2]string{target, dep.Component}].project
		if ref.generator == nil {
			if !dep.IsRequired() {
				continue
			}
			return fmt.Errorf("%w: include required Terraform deployment %q in stack %q in the generated projects", errUtils.ErrAtlantisRepositoryConfig, dep.Component, target)
		}
		p.DependsOn = append(p.DependsOn, d.generator.output.Projects[ref.index].Name)
	}
	slices.Sort(p.DependsOn)
	return d.generator.paths.addFileDependencies(p, section)
}

func (paths *atlantisPaths) addFileDependencies(p *schema.AtlantisProjectConfig, section map[string]any) error {
	var deps schema.Dependencies
	if err := mapstructure.Decode(section, &deps); err != nil {
		return err
	}
	if err := deps.Normalize(); err != nil {
		return err
	}
	watches := p.Autoplan.WhenModified
	for i := range deps.Components {
		dep := &deps.Components[i]
		if !dep.IsFileDependency() && !dep.IsFolderDependency() {
			continue
		}
		relative, err := paths.dependencyWatches(dep)
		if err != nil {
			return err
		}
		watches = append(watches, relative...)
	}
	slices.Sort(watches)
	p.Autoplan.WhenModified = slices.Compact(watches)
	return nil
}

func (paths *atlantisPaths) dependencyWatches(dep *schema.ComponentDependency) ([]string, error) {
	if dep.Path == "" || strings.HasPrefix(dep.Path, "!") || (dep.LiteralPath && schema.HasDependencyGlob(dep.Path)) {
		return nil, fmt.Errorf("%w: unsupported Atlantis watch path %q", errUtils.ErrAtlantisRepositoryConfig, dep.Path)
	}
	target := dep.Path
	if !filepath.IsAbs(target) {
		target = filepath.Join(paths.commandDir, target)
	}
	if dep.IsFolderDependency() {
		target = filepath.Join(target, "**", "*")
	}
	return paths.relativeWatches([]string{target})
}
