package dependencies

import (
	"maps"
	"slices"
)

// ComponentByKind selects an exact component instance in a described stack.
func ComponentByKind(stacks map[string]any, stack, name, kind string) map[string]any {
	section, _ := stacks[stack].(map[string]any)
	components, _ := section["components"].(map[string]any)
	members, _ := components[kind].(map[string]any)
	instance, _ := members[name].(map[string]any)
	return instance
}

// LookupComponent honors an explicit kind even when the target is missing.
// Untyped requests search preferred kinds first, then other kinds in lexical order.
func LookupComponent(stacks map[string]any, stack, name, kind string, order []string) (map[string]any, string) {
	if kind != "" {
		return ComponentByKind(stacks, stack, name, kind), kind
	}
	section, _ := stacks[stack].(map[string]any)
	components, _ := section["components"].(map[string]any)
	if len(components) == 0 {
		return nil, ""
	}
	for _, candidate := range order {
		if instance := ComponentByKind(stacks, stack, name, candidate); instance != nil {
			return instance, candidate
		}
	}
	for _, candidate := range slices.Sorted(maps.Keys(components)) {
		if !slices.Contains(order, candidate) {
			if instance := ComponentByKind(stacks, stack, name, candidate); instance != nil {
				return instance, candidate
			}
		}
	}
	return nil, ""
}
