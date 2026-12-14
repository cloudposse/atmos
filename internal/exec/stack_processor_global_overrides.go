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
		if err := mergeGlobalOverridesIntoComponent(atmosConfig, component, globalOverrides); err != nil {
			return fmt.Errorf("%w for component %q (%s) in the stack manifest '%s'", err, name, componentType, relativeFilePath)
		}
	}
	return nil
}

// mergeGlobalOverridesIntoComponent deep-merges the root-level overrides over a component's own overrides.
func mergeGlobalOverridesIntoComponent(atmosConfig *schema.AtmosConfiguration, component, globalOverrides map[string]any) error {
	componentOverrides := map[string]any{}
	if existing, exists := component[cfg.OverridesSectionName]; exists && existing != nil {
		existingMap, ok := existing.(map[string]any)
		if !ok {
			return errUtils.ErrInvalidComponentOverrides
		}
		componentOverrides = existingMap
	}
	merged, err := m.Merge(atmosConfig, []map[string]any{componentOverrides, globalOverrides})
	if err != nil {
		return err
	}
	component[cfg.OverridesSectionName] = merged
	return nil
}
