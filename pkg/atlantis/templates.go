package atlantis

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TemplateOptions selects repository and project templates. Choose is optional and
// is called only when a default cannot be inferred.
type TemplateOptions struct {
	ConfigTemplate, ProjectTemplate string
	Choose                          func(kind string, names []string) (string, error)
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
			return nil, fmt.Errorf("%w: decoding inline %s template: %w", errUtils.ErrAtlantisRepositoryConfig, t.kind, err)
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
			return nil, AmbiguousTemplate(t.kind, names)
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

// Atlantis accepts repo schema versions 2 and 3. Default before comparing the
// settings contributed by separate projects, including explicit CLI selections.
func normalizeAtlantisRepoConfig(repo *schema.AtlantisRepoConfig) (*schema.AtlantisRepoConfig, error) {
	if repo == nil {
		repo = &schema.AtlantisRepoConfig{}
	}
	if repo.Version == nil {
		repo.Version = new(3)
	}
	if *repo.Version != 2 && *repo.Version != 3 {
		return nil, fmt.Errorf("%w: unsupported repository template version %d; use 2 or 3", errUtils.ErrAtlantisRepositoryConfig, *repo.Version)
	}
	return repo, nil
}

// AmbiguousTemplate reports the available choices for a noninteractive caller.
func AmbiguousTemplate(kind string, names []string) error {
	defer perf.Track(nil, "atlantis.AmbiguousTemplate")()

	return fmt.Errorf("%w: multiple Atlantis %s templates are configured (%s). Select one with --%s-template",
		errUtils.ErrMissingInput, kind, strings.Join(slices.Sorted(slices.Values(names)), ", "), kind)
}
