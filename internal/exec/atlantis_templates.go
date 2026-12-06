package exec

import (
	"fmt"
	"maps"
	"slices"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

type atlantisGenerationOptions struct {
	configTemplate, projectTemplate string
	stacks, components              []string
	selectors                       AffectedFilter
	affectedProjects                map[[2]string]bool
	chooseTemplate                  func(string, []string) (string, error)
}

// An inferred selection is shared by deployments without an override. Inline
// settings and explicit stack template names are always local to that deployment.
type atlantisTemplates[T any] struct {
	kind        string
	definitions map[string]T
	selected    string
	inferred    string
	choose      func(string, []string) (string, error)
}

func (t *atlantisTemplates[T]) lookup(name string) (*T, error) {
	template, ok := t.definitions[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s template %q is not defined in integrations.atlantis.%s_templates", errUtils.ErrAtlantisRepositoryConfig, t.kind, name, t.kind)
	}
	return &template, nil
}

func (t *atlantisTemplates[T]) resolve(settings map[string]any) (*T, error) {
	if t.selected != "" {
		return t.lookup(t.selected)
	}
	if inline, ok := settings[t.kind+"_template"].(map[string]any); ok {
		var template T
		if err := mapstructure.Decode(inline, &template); err != nil {
			return nil, err
		}
		return &template, nil
	}
	if name, _ := settings[t.kind+"_template_name"].(string); name != "" {
		return t.lookup(name)
	}
	return t.defaultTemplate()
}

func (t *atlantisTemplates[T]) defaultTemplate() (*T, error) {
	if len(t.definitions) == 0 {
		return nil, nil
	}
	if t.inferred == "" {
		names := slices.Sorted(maps.Keys(t.definitions))
		switch {
		case len(names) == 1:
			t.inferred = names[0]
		case t.choose == nil:
			return nil, ambiguousAtlantisTemplate(t.kind, names)
		default:
			selected, err := t.choose(t.kind, names)
			if err != nil {
				return nil, err
			}
			t.inferred = selected
		}
	}
	return t.lookup(t.inferred)
}

func renderAtlantisTemplate(template *schema.AtlantisProjectConfig, expand func(string) string) schema.AtlantisProjectConfig {
	project := *template
	project.Name = expand(project.Name)
	project.Dir = expand(project.Dir)
	project.Workspace = expand(project.Workspace)
	project.Workflow = expand(project.Workflow)
	project.Autoplan.WhenModified = slices.Clone(project.Autoplan.WhenModified)
	for i, pattern := range project.Autoplan.WhenModified {
		project.Autoplan.WhenModified[i] = expand(pattern)
	}
	return project
}
