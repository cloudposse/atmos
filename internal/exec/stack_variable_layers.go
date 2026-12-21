package exec

import (
	"fmt"
	"maps"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// deferredVariableLayer retains the source list for raw manifest inspection.
type deferredVariableLayer struct {
	kind, name string
	layers     []any
}

// Normalize a component's ordered input files before inheritance merges its
// manifest with others. Native -var-file replaces an entire variable value.
func normalizeVariableLayers(manifest map[string]any, file string, config *schema.AtmosConfiguration) ([]deferredVariableLayer, error) {
	var deferred []deferredVariableLayer
	components, _ := manifest[cfg.ComponentsSectionName].(map[string]any)
	for _, kind := range []string{cfg.TerraformComponentType, cfg.PackerComponentType} {
		entries, _ := components[kind].(map[string]any)
		for name, raw := range entries {
			component, _ := raw.(map[string]any)
			layers, ok := component[cfg.VarsSectionName].([]any)
			if !ok {
				continue
			}
			vars, hasInclude, err := mergeVariableLayers(layers, file, kind, name, config)
			if err != nil {
				return nil, err
			}
			if hasInclude {
				deferred = append(deferred, deferredVariableLayer{kind, name, layers})
			}
			component[cfg.VarsSectionName] = vars
		}
	}
	return deferred, nil
}

func mergeVariableLayers(layers []any, file, kind, name string, config *schema.AtmosConfiguration) (map[string]any, bool, error) {
	vars := make(map[string]any)
	deferred := false
	for i, layer := range layers {
		if mapping, ok := layer.(map[string]any); ok {
			maps.Copy(vars, mapping)
			continue
		}
		if text, ok := layer.(string); ok && isDeferredVariableInclude(text, config) {
			// Any earlier assignment could be replaced by this include. Keep it
			// visibly unresolved until a later mapping supplies a known value.
			for key := range vars {
				vars[key] = layer
			}
			m.DeferMapDefault(vars, text)
			deferred = true
			continue
		}
		return nil, false, fmt.Errorf("%w: %s: components.%s.%s.vars[%d] must resolve to a mapping", errUtils.ErrInvalidVarsSection, file, kind, name, i)
	}
	return vars, deferred, nil
}

// staticTemplateVars retains the private naming input separately from the
// projected vars returned by manifest loading and serialization.
type staticTemplateVars struct {
	component map[string]any
	vars      map[string]any
}

func finishStaticVariableLayers(config *schema.AtmosConfiguration, stack map[string]any, forNaming bool) []staticTemplateVars {
	var inputs []staticTemplateVars
	explicitName := getStackManifestName(stack) != ""
	components, _ := stack[cfg.ComponentsSectionName].(map[string]any)
	for _, kind := range []string{cfg.TerraformComponentType, cfg.PackerComponentType} {
		entries, _ := components[kind].(map[string]any)
		for _, entry := range entries {
			component, _ := entry.(map[string]any)
			vars, _ := component[cfg.VarsSectionName].(map[string]any)
			source, partial := m.MapDefault(vars)
			if !partial {
				continue
			}
			// Different inherited components can share source data. Give each
			// consumer its own vars before removing the merge-only default.
			projected := maps.Clone(vars)
			m.TakeMapDefault(projected)
			component[cfg.VarsSectionName] = projected
			if explicitName {
				continue
			}
			if config.Stacks.NameTemplate == "" {
				maskMissingPatternVars(projected, config.Stacks.NamePattern, source)
			} else if forNaming {
				inputs = append(inputs, staticTemplateVars{component, maps.Clone(vars)})
			}
		}
	}
	return inputs
}

// A missing pattern input can also be supplied by the include. Leaving it
// absent would let native naming fall back to the physical filename.
func maskMissingPatternVars(vars map[string]any, pattern, source string) {
	for _, token := range strings.Split(pattern, "-") {
		switch token {
		case "{namespace}", "{environment}", "{stage}", "{tenant}":
			key := strings.Trim(token, "{}")
			if _, exists := vars[key]; !exists {
				vars[key] = source
			}
		}
	}
}

func isDeferredVariableInclude(text string, config *schema.AtmosConfiguration) bool {
	if config == nil || !config.DeferStackIncludes {
		return false
	}
	if source, tagged := yamlsource.Decode(text); tagged {
		return source.Tag == u.AtmosYamlFuncInclude
	}
	strict, err := u.ExplicitYAMLTags(config)
	tag, _, _ := strings.Cut(text, " ")
	return err == nil && !strict && tag == u.AtmosYamlFuncInclude
}

// Keep the ordered include expressions in StackConfig. Consumers of
// DeepMergedConfig need a mapping even when an included file is unavailable.
func rawVariableLayerManifest(manifest map[string]any, deferred []deferredVariableLayer) (map[string]any, error) {
	if len(deferred) == 0 {
		return manifest, nil
	}
	raw, err := m.DeepCopyMap(manifest)
	if err != nil {
		return nil, err
	}
	components := raw[cfg.ComponentsSectionName].(map[string]any)
	for _, item := range deferred {
		entries := components[item.kind].(map[string]any)
		entries[item.name].(map[string]any)[cfg.VarsSectionName] = item.layers
	}
	return raw, nil
}
