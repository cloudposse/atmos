package output

import (
	"fmt"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
)

// ResolveType finds the single component type that defines a component name in a stack. The stacks
// map has the shape that `describe stacks` returns: stacks[stack]["components"][type][name].
//
// A name must be unique across types (FR-016). A name that two types share fails with
// ErrOutputAmbiguousComponent and names both types.
func ResolveType(stacks map[string]any, ref ComponentRef) (string, error) {
	stackSection, ok := stacks[ref.Stack].(map[string]any)
	if !ok {
		return "", fmt.Errorf("%w: component %q in stack %q (stack not found)", errUtils.ErrOutputComponentNotFound, ref.Component, ref.Stack)
	}
	components, _ := stackSection["components"].(map[string]any)

	var types []string
	for componentType, section := range components {
		byName, ok := section.(map[string]any)
		if !ok {
			continue
		}
		if _, found := byName[ref.Component]; found {
			types = append(types, componentType)
		}
	}
	sort.Strings(types)

	switch len(types) {
	case 0:
		return "", fmt.Errorf("%w: component %q in stack %q", errUtils.ErrOutputComponentNotFound, ref.Component, ref.Stack)
	case 1:
		return types[0], nil
	default:
		return "", fmt.Errorf("%w: component %q in stack %q is defined as %s; rename one of the components",
			errUtils.ErrOutputAmbiguousComponent, ref.Component, ref.Stack, strings.Join(types, " and "))
	}
}
