package exec

import (
	"slices"

	comp "github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/list/dependencies"
)

// componentSectionSearchOrder returns every component-type section name to search when
// resolving a dependency's component config. Combines the legacy types that predate the
// component-provider registry (terraform/helmfile/packer, never registered via
// component.Register) with every dynamically registered provider type (helm, kubernetes,
// ansible, container, emulator, and any future type such as aws/cloudformation), so a new
// registered component type needs no additional touch here.
func componentSectionSearchOrder() []string {
	// Start with the canonical types also used for affected deletion detection.
	types := slices.Clone(deletableComponentTypes)
	for _, componentType := range comp.ListTypes() {
		if !slices.Contains(types, componentType) {
			types = append(types, componentType)
		}
	}
	return types
}

// An affected instance already has a kind. Only untyped callers such as
// describe dependents should fall back to the configured search order.
func lookupDependentComponent(stacks map[string]any, stack, name, kind string) (map[string]any, string) {
	var order []string
	if kind == "" {
		order = componentSectionSearchOrder()
	}
	return dependencies.LookupComponent(stacks, stack, name, kind, order)
}

func findComponentSectionInCachedStacksByType(stacks map[string]any, stackName, componentName, componentType string) map[string]any {
	return dependencies.ComponentByKind(stacks, stackName, componentName, componentType)
}
