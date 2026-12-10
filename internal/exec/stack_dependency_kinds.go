package exec

import (
	"fmt"
	"slices"
	"sort"

	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// checkDependencyKinds fails when a `dependencies.components` entry names a `kind` that is not a
// component type (FR-009a). A registered type, a type that the stack itself defines under
// `components`, and `container` are valid. File and folder dependencies are not component
// dependencies and are not checked. The check runs while the stack loads, so every command sees it.
func checkDependencyKinds(stackName string, config map[string]any, registered []string) error {
	defer perf.Track(nil, "exec.checkDependencyKinds")()

	components, _ := config[cfg.ComponentsSectionName].(map[string]any)
	supported := slices.Clone(registered)
	if len(supported) == 0 {
		// A narrow build that registers no component type has nothing to check against.
		return nil
	}
	for componentType := range components {
		if !slices.Contains(supported, componentType) {
			supported = append(supported, componentType)
		}
	}
	sort.Strings(supported)

	for _, componentType := range sortedKeys(components) {
		byName, ok := components[componentType].(map[string]any)
		if !ok {
			continue
		}
		for _, name := range sortedKeys(byName) {
			if err := checkComponentDependencyKinds(stackName, componentType, name, byName[name], supported); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkComponentDependencyKinds(stackName, componentType, name string, raw any, supported []string) error {
	section, _ := raw.(map[string]any)
	dependencies, _ := section["dependencies"].(map[string]any)
	if len(dependencies) == 0 {
		return nil
	}
	// A parse error is reported where the dependencies are used. Only the kinds are checked here.
	deps, err := schema.ParseComponentDependencies(dependencies, componentType, stackName)
	if err != nil {
		return nil
	}
	if err := component.ValidateDependencyKindsAmong(deps, supported); err != nil {
		return fmt.Errorf("stack %q, component %q (%s): %w", stackName, name, componentType, err)
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
