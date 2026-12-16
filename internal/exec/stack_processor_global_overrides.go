package exec

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/edition"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// globalOverridesAllTypesBehavior is the edition behavior key for applying the root-level `overrides`
// section to every component type. Earlier editions applied it only to Terraform and Helmfile
// components, the two types whose type-level `overrides` sections it is merged with.
const globalOverridesAllTypesBehavior = "stacks.global_overrides_all_component_types"

// builtInComponentTypes lists the component types that the stack processor handles itself. Every other type
// is a custom component type.
var builtInComponentTypes = map[string]bool{
	cfg.TerraformComponentType:      true,
	cfg.HelmfileComponentType:       true,
	cfg.PackerComponentType:         true,
	cfg.AnsibleComponentType:        true,
	cfg.KubernetesComponentType:     true,
	cfg.HelmComponentType:           true,
	cfg.CloudFormationComponentType: true,
}

// rootOverridesKey is the internal component key that holds the root-level `overrides` injected into a
// custom-type component. They are kept apart from the component's own `overrides`, which inheritance carries
// from base components, so the root-level overrides are applied once after inheritance instead of once per
// base. The key is consumed, and removed, when the component's overrides are applied.
const rootOverridesKey = "__root_overrides"

// overridesChain carries the root-level `overrides` through the import chain, split into the overrides
// of the manifest and its importers (inline) and the overrides received from earlier imports (imports),
// like the Terraform and Helmfile override chains.
type overridesChain struct {
	inline  map[string]any
	imports map[string]any
}

// applyGlobalOverridesToOtherTypes adds the root-level `overrides` that apply to a manifest to the
// components it defines whose type has no type-level overrides chain (every type other than Terraform
// and Helmfile), such as native Helm, Kubernetes, Packer and Ansible components. The root-level
// overrides take precedence over a component's own `overrides`, as they do for Terraform components,
// and a type-level section such as `helm.overrides` is applied over both afterwards.
func applyGlobalOverridesToOtherTypes(atmosConfig *schema.AtmosConfiguration, stackConfig, globalOverrides map[string]any, relativeFilePath string) error {
	if len(globalOverrides) == 0 {
		return nil
	}
	components, ok := stackConfig[cfg.ComponentsSectionName].(map[string]any)
	if !ok {
		return nil
	}
	enabled, err := globalOverridesAllTypesEnabled(atmosConfig)
	if err != nil || !enabled {
		return err
	}
	for componentType, value := range components {
		if componentType == cfg.TerraformComponentType || componentType == cfg.HelmfileComponentType {
			continue
		}
		if typeComponents, ok := value.(map[string]any); ok {
			if err := mergeGlobalOverridesIntoType(atmosConfig, typeComponents, globalOverrides, componentType, relativeFilePath); err != nil {
				return err
			}
		}
	}
	return nil
}

// globalOverridesAllTypesEnabled reports whether the active edition applies the root-level overrides
// to every component type. A malformed pin is returned as an error.
func globalOverridesAllTypesEnabled(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, globalOverridesAllTypesBehavior)
}

// mergeGlobalOverridesIntoType merges the root-level overrides into every component of one type.
func mergeGlobalOverridesIntoType(atmosConfig *schema.AtmosConfiguration, typeComponents, globalOverrides map[string]any, componentType, relativeFilePath string) error {
	for name, componentValue := range typeComponents {
		component, ok := componentValue.(map[string]any)
		if !ok {
			continue
		}
		if err := mergeGlobalOverridesIntoComponent(atmosConfig, component, globalOverrides, componentType); err != nil {
			return fmt.Errorf("%w for component %q (%s) in the stack manifest '%s'", err, name, componentType, relativeFilePath)
		}
	}
	return nil
}

// mergeGlobalOverridesIntoComponent deep-merges the root-level overrides over a component's own overrides. For
// a custom component type they are recorded apart from the component's own overrides instead, because a
// component that inherits from a base would otherwise receive them from every base as well.
func mergeGlobalOverridesIntoComponent(
	atmosConfig *schema.AtmosConfiguration, component, globalOverrides map[string]any, componentType string,
) error {
	componentOverrides := map[string]any{}
	if existing, exists := component[cfg.OverridesSectionName]; exists && existing != nil {
		existingMap, ok := existing.(map[string]any)
		if !ok {
			return errUtils.ErrInvalidComponentOverrides
		}
		componentOverrides = existingMap
	}
	if !builtInComponentTypes[componentType] {
		recorded, _ := component[rootOverridesKey].(map[string]any)
		merged, err := m.Merge(atmosConfig, []map[string]any{recorded, globalOverrides})
		if err != nil {
			return err
		}
		component[rootOverridesKey] = merged
		return nil
	}
	merged, err := m.Merge(atmosConfig, []map[string]any{componentOverrides, globalOverrides})
	if err != nil {
		return err
	}
	component[cfg.OverridesSectionName] = merged
	return nil
}

// foldRootOverridesIntoComponent merges the recorded root-level overrides over a custom component's own
// overrides, which already include the ones inherited from its bases, and removes the internal record.
func foldRootOverridesIntoComponent(atmosConfig *schema.AtmosConfiguration, component map[string]any) error {
	recorded, exists := component[rootOverridesKey]
	if !exists {
		return nil
	}
	delete(component, rootOverridesKey)
	root, ok := recorded.(map[string]any)
	if !ok || len(root) == 0 {
		return nil
	}
	own, _ := component[cfg.OverridesSectionName].(map[string]any)
	if atmosConfig == nil {
		atmosConfig = &schema.AtmosConfiguration{}
	}
	// The component's list merge strategy, then the one its own overrides declare, then the one the root-level
	// overrides declare decide how the lists fold, as they decide it when the folded overrides are applied.
	settings, _ := component[cfg.SettingsSectionName].(map[string]any)
	ownSettings, _ := own[cfg.SettingsSectionName].(map[string]any)
	rootSettings, _ := root[cfg.SettingsSectionName].(map[string]any)
	merged, err := m.Merge(effectiveAtmosConfig(atmosConfig, settings, ownSettings, rootSettings), []map[string]any{own, root})
	if err != nil {
		return err
	}
	component[cfg.OverridesSectionName] = merged
	return nil
}

// customComponentOverridable lists the component sections the `overrides` of a custom component type are
// applied to. They are the sections shared by every component type.
var customComponentOverridable = []string{cfg.VarsSectionName, cfg.SettingsSectionName, cfg.EnvSectionName}

// applyOverridesToCustomComponent deep-merges the `overrides` of a custom-type component (its own overrides
// and the root-level overrides merged into them) over the component's vars, settings and env, so the
// effective values the component exposes honor the overrides, as they do for Terraform components. It is a
// no-op when the active edition predates the behavior, so earlier editions keep their results.
func applyOverridesToCustomComponent(atmosConfig *schema.AtmosConfiguration, component map[string]any) error {
	if err := foldRootOverridesIntoComponent(atmosConfig, component); err != nil {
		return err
	}
	enabled, err := globalOverridesAllTypesEnabled(atmosConfig)
	if err != nil || !enabled {
		return err
	}
	overrides, ok := component[cfg.OverridesSectionName].(map[string]any)
	if !ok {
		return nil
	}
	// The component's list merge strategy, then its overrides', decide how lists merge; the global one is the fallback.
	componentSettings, _ := component[cfg.SettingsSectionName].(map[string]any)
	overrideSettings, _ := overrides[cfg.SettingsSectionName].(map[string]any)
	if atmosConfig == nil {
		atmosConfig = &schema.AtmosConfiguration{}
	}
	mergeConfig := effectiveAtmosConfig(atmosConfig, componentSettings, overrideSettings)
	for _, section := range customComponentOverridable {
		override, ok := overrides[section].(map[string]any)
		if !ok || len(override) == 0 {
			continue
		}
		base, _ := component[section].(map[string]any)
		merged, err := m.Merge(mergeConfig, []map[string]any{base, override})
		if err != nil {
			return err
		}
		component[section] = merged
	}
	return nil
}
