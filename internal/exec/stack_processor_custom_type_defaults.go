package exec

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// reservedStackSectionNames are stack-manifest top-level keys that carry their own
// meaning. A custom component type that happens to share one of these names never
// treats that section as its component-type defaults.
var reservedStackSectionNames = map[string]bool{
	cfg.ImportSectionName:       true,
	cfg.NameSectionName:         true,
	cfg.OverridesSectionName:    true,
	cfg.HooksSectionName:        true,
	cfg.SecretsSectionName:      true,
	cfg.VarsSectionName:         true,
	cfg.SettingsSectionName:     true,
	cfg.VersionSectionName:      true,
	cfg.LocalsSectionName:       true,
	cfg.EnvSectionName:          true,
	cfg.DependenciesSectionName: true,
	cfg.MetadataSectionName:     true,
	cfg.ComponentsSectionName:   true,
	cfg.AuthSectionName:         true,
	cfg.GenerateSectionName:     true,
	cfg.RetrySectionName:        true,
	"compositions":              true,
	"workflows":                 true,
}

// customComponentTypeDefaults returns the stack-level component-type defaults section
// for a custom component type (for example the top-level `container:` or `emulator:`
// section), mirroring how `terraform:` provides defaults for every Terraform component.
// It returns nil when the stack does not declare the section. The `metadata` key is
// dropped because metadata (component identity, abstract type, inheritance) is always
// per-component, as it is for built-in component types.
func customComponentTypeDefaults(stackConfig map[string]any, componentType, stackName string) (map[string]any, error) {
	if reservedStackSectionNames[componentType] {
		return nil, nil
	}
	raw, ok := stackConfig[componentType]
	if !ok || raw == nil {
		return nil, nil
	}
	section, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: the '%s' component-type section must be a map, got %T in stack '%s'",
			errUtils.ErrInvalidConfig, componentType, raw, stackName)
	}
	defaults := make(map[string]any, len(section))
	for k, v := range section {
		if k == cfg.MetadataSectionName {
			continue
		}
		defaults[k] = v
	}
	return defaults, nil
}

// mergeCustomComponentTypeDefaults deep-merges the component-type defaults beneath a
// custom component's resolved configuration, so the component's own values (including
// anything it inherited through `metadata.inherits`) take precedence over the
// type-level defaults. The inputs are not mutated. The list merge strategy honors
// `settings.list_merge_strategy` from the type defaults and the component (the
// component wins), layered over the strategy already carried by atmosConfig, so
// `append` keeps type-level list items instead of replacing them.
func mergeCustomComponentTypeDefaults(
	atmosConfig *schema.AtmosConfiguration,
	typeDefaults map[string]any,
	componentMap map[string]any,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "exec.mergeCustomComponentTypeDefaults")()

	if len(typeDefaults) == 0 {
		return componentMap, nil
	}
	typeSettings, _ := typeDefaults[cfg.SettingsSectionName].(map[string]any)
	componentSettings, _ := componentMap[cfg.SettingsSectionName].(map[string]any)
	effectiveCfg := effectiveAtmosConfig(atmosConfig, typeSettings, componentSettings)
	return m.Merge(effectiveCfg, []map[string]any{typeDefaults, componentMap})
}
