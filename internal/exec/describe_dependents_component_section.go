package exec

import (
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	comp "github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/list/dependencies"
)

// resolveProvidedComponentSection finds the section of the component whose dependents are
// requested. An explicit kind selects that type only: args.ComponentType (the user's --type)
// or, when that is unset, the internal args.componentType carried by affected traversal.
// Without a kind, the first type in componentSectionSearchOrder that defines the component
// wins, unless args.rejectAmbiguousType is set and the name is defined under more than one
// type, which is reported as ErrAmbiguousComponentType so the dependents of the wrong
// component are never returned silently.
func resolveProvidedComponentSection(stacks map[string]any, args *DescribeDependentsArgs) (map[string]any, string, error) {
	kind := args.ComponentType
	if kind == "" {
		kind = args.componentType
	}
	if kind == "" && args.rejectAmbiguousType {
		if types := componentTypesDefining(stacks, args.Stack, args.Component); len(types) > 1 {
			return nil, "", errUtils.Build(errUtils.ErrAmbiguousComponentType).
				WithExplanationf("The component `%s` in the stack `%s` is defined as %s.", args.Component, args.Stack, strings.Join(types, ", ")).
				WithHintf("Select the component type with `--type`, for example `--type %s`.", types[0]).
				WithContext("component", args.Component).
				WithContext("stack", args.Stack).
				WithExitCode(2).
				Err()
		}
	}
	section, componentType := lookupDependentComponent(stacks, args.Stack, args.Component, kind)
	return section, componentType, nil
}

// componentTypesDefining returns the sorted component types under which componentName is
// defined in the stack.
func componentTypesDefining(stacks map[string]any, stackName, componentName string) []string {
	stackSection, ok := stacks[stackName].(map[string]any)
	if !ok {
		return nil
	}
	componentsSection, ok := stackSection["components"].(map[string]any)
	if !ok {
		return nil
	}
	var types []string
	for componentType := range componentsSection {
		if findComponentSectionInCachedStacksByType(stacks, stackName, componentName, componentType) != nil {
			types = append(types, componentType)
		}
	}
	sort.Strings(types)
	return types
}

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
