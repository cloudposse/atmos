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

// rootOverridesKey is the internal component key that records the root-level `overrides` declarations that
// reach a component of a type without a type-level overrides chain. They are kept apart from the component's
// own `overrides`, so every declaration is applied once: when several manifests declare the same component,
// or a custom component inherits from a base, the stack merge combines the records by declaration instead of
// merging the declarations' lists into each other. The key is consumed, and removed, when the records are
// folded into the component's overrides.
const rootOverridesKey = "__root_overrides"

// overridesChain carries the root-level `overrides` declarations through the import chain, split into the
// declarations of the manifest and its importers (inline) and the declarations received from earlier imports
// (imports), like the Terraform and Helmfile override chains. Each map holds declarations by key (see
// rootOverridesDeclaration). The position is the manifest's place in the import tree, empty at the top.
type overridesChain struct {
	inline   map[string]any
	imports  map[string]any
	position string
}

// applyGlobalOverridesToOtherTypes adds the root-level `overrides` that apply to a manifest to the
// components it defines whose type has no type-level overrides chain (every type other than Terraform
// and Helmfile), such as native Helm, Kubernetes, Packer and Ansible components. The root-level
// overrides take precedence over a component's own `overrides`, as they do for Terraform components,
// and a type-level section such as `helm.overrides` is applied over both afterwards.
func applyGlobalOverridesToOtherTypes(atmosConfig *schema.AtmosConfiguration, stackConfig, declarations map[string]any, relativeFilePath string) error {
	if len(declarations) == 0 {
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
	records, err := encodeRootOverrides(declarations)
	if err != nil {
		return err
	}
	for componentType, value := range components {
		if err := recordGlobalOverridesInType(value, records, componentType, relativeFilePath); err != nil {
			return err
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

// recordGlobalOverridesInType records the root-level overrides declarations in every component of one type.
// The records are folded into the component's own overrides once every declaration of the component has
// merged: for built-in types at the top of the import tree, for custom types after inheritance. Terraform
// and Helmfile components receive the root-level overrides through their own override chains instead.
func recordGlobalOverridesInType(value any, records map[string]any, componentType, relativeFilePath string) error {
	typeComponents, ok := value.(map[string]any)
	if !ok || componentType == cfg.TerraformComponentType || componentType == cfg.HelmfileComponentType {
		return nil
	}
	for name, componentValue := range typeComponents {
		component, ok := componentValue.(map[string]any)
		if !ok {
			continue
		}
		if existing := component[cfg.OverridesSectionName]; existing != nil {
			if _, ok := existing.(map[string]any); !ok {
				return fmt.Errorf("%w for component %q (%s) in the stack manifest '%s'", errUtils.ErrInvalidComponentOverrides, name, componentType, relativeFilePath)
			}
		}
		recorded, _ := component[rootOverridesKey].(map[string]any)
		component[rootOverridesKey] = unionRootOverrides(recorded, records)
	}
	return nil
}

// foldRootOverridesIntoComponent merges the recorded root-level overrides over a component's own overrides,
// which for a custom component already include the ones inherited from its bases, and removes the records.
func foldRootOverridesIntoComponent(atmosConfig *schema.AtmosConfiguration, component map[string]any) error {
	recorded, exists := component[rootOverridesKey]
	if !exists {
		return nil
	}
	delete(component, rootOverridesKey)
	if atmosConfig == nil {
		atmosConfig = &schema.AtmosConfiguration{}
	}
	root, err := mergedRootOverrides(atmosConfig, recorded)
	if err != nil || len(root) == 0 {
		return err
	}
	own, _ := component[cfg.OverridesSectionName].(map[string]any)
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
