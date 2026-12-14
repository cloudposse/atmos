package exec

import (
	"slices"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	comp "github.com/cloudposse/atmos/pkg/component"
)

// resolveProvidedComponentSection finds the section of the component whose dependents are
// requested. An explicit args.ComponentType selects that type only. Without it, the first
// type in componentSectionSearchOrder that defines the component wins, unless
// args.rejectAmbiguousType is set and the name is defined under more than one type, which
// is reported as ErrAmbiguousComponentType so the dependents of the wrong component are
// never returned silently.
func resolveProvidedComponentSection(stacks map[string]any, args *DescribeDependentsArgs) (map[string]any, string, error) {
	if args.ComponentType != "" {
		return findComponentSectionInCachedStacksByType(stacks, args.Stack, args.Component, args.ComponentType), args.ComponentType, nil
	}
	if args.rejectAmbiguousType {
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
	section, componentType := findComponentSectionInCachedStacksWithType(stacks, args.Stack, args.Component)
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

// findComponentSectionInCachedStacks extracts a component section from pre-computed stacks.
// Returns nil if the stack or component is not found (caller falls back to ExecuteDescribeComponent).
func findComponentSectionInCachedStacks(stacks map[string]any, stackName, componentName string) map[string]any {
	component, _ := findComponentSectionInCachedStacksWithType(stacks, stackName, componentName)
	return component
}

func findComponentSectionInCachedStacksWithType(stacks map[string]any, stackName, componentName string) (map[string]any, string) {
	stackSection, ok := stacks[stackName].(map[string]any)
	if !ok {
		return nil, ""
	}
	componentsSection, ok := stackSection["components"].(map[string]any)
	if !ok {
		return nil, ""
	}
	componentTypes := componentSectionSearchOrder()
	// Match the same configured component-type precedence as describe component.
	// Unknown component types are considered afterward in lexical order.
	for _, componentType := range componentTypes {
		if comp := findComponentSectionInCachedStacksByType(stacks, stackName, componentName, componentType); comp != nil {
			return comp, componentType
		}
	}
	knownTypes := make(map[string]struct{}, len(componentTypes))
	for _, componentType := range componentTypes {
		knownTypes[componentType] = struct{}{}
	}
	remainingTypes := make([]string, 0, len(componentsSection))
	for componentType := range componentsSection {
		if _, ok := knownTypes[componentType]; !ok {
			remainingTypes = append(remainingTypes, componentType)
		}
	}
	sort.Strings(remainingTypes)
	for _, componentType := range remainingTypes {
		if comp := findComponentSectionInCachedStacksByType(stacks, stackName, componentName, componentType); comp != nil {
			return comp, componentType
		}
	}
	return nil, ""
}

func findComponentSectionInCachedStacksByType(stacks map[string]any, stackName, componentName, componentType string) map[string]any {
	stackSection, ok := stacks[stackName].(map[string]any)
	if !ok {
		return nil
	}
	componentsSection, ok := stackSection["components"].(map[string]any)
	if !ok {
		return nil
	}
	componentTypeMap, ok := componentsSection[componentType].(map[string]any)
	if !ok {
		return nil
	}
	component, _ := componentTypeMap[componentName].(map[string]any)
	return component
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
