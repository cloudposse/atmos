package exec

import (
	"fmt"
	"maps"

	"github.com/go-viper/mapstructure/v2"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// dependencyIndexEntry holds pre-parsed component data for dependency lookups.
type dependencyIndexEntry struct {
	StackName                 string
	StackComponentName        string
	StackComponentType        string
	StackComponentMap         map[string]any
	StackComponentVarsSection map[string]any
	StackComponentVars        schema.Context
	SettingsSection           map[string]any
	DepSource                 dependencySource
	DependsOn                 schema.ComponentDependency
}

// dependencyIndex maps a component name to all (stack, component) pairs that depend on it.
// Built once from the stacks data, it eliminates the O(N*M) scan in ExecuteDescribeDependents.
type dependencyIndex map[string][]dependencyIndexEntry

// buildDependencyIndex pre-parses all components across all stacks and builds a reverse
// dependency index: for each component name X, the index contains all entries where some
// component in some stack declares a dependency on X.
func buildDependencyIndex(stacks map[string]any) dependencyIndex {
	idx, _ := buildDependencyIndexWithError(stacks)
	return idx
}

func buildDependencyIndexWithError(stacks map[string]any, leftDelims ...string) (dependencyIndex, error) {
	leftDelim := ""
	if len(leftDelims) > 0 {
		leftDelim = leftDelims[0]
	}
	idx := make(dependencyIndex)

	for stackName, stackSection := range stacks {
		stackSectionMap, ok := stackSection.(map[string]any)
		if !ok {
			continue
		}
		stackComponentsSection, ok := stackSectionMap["components"].(map[string]any)
		if !ok {
			continue
		}

		for stackComponentType, stackComponentTypeSection := range stackComponentsSection {
			stackComponentTypeSectionMap, ok := stackComponentTypeSection.(map[string]any)
			if !ok {
				continue
			}

			for stackComponentName, stackComponent := range stackComponentTypeSectionMap {
				if err := indexComponentDependencies(
					idx, stackName, stackComponentType, stackComponentName, stackComponent, leftDelim,
				); err != nil {
					return nil, err
				}
			}
		}
	}

	return idx, nil
}

// indexComponentDependencies parses a single component and adds its dependencies to the index.
func indexComponentDependencies(
	idx dependencyIndex,
	stackName, stackComponentType, stackComponentName string,
	stackComponent any,
	leftDelim string,
) error {
	stackComponentMap, ok := stackComponent.(map[string]any)
	if !ok {
		return nil
	}

	if isAbstractOrDisabled(stackComponentMap, stackComponentName) {
		return nil
	}

	stackComponentVarsSection, ok := stackComponentMap["vars"].(map[string]any)
	if !ok {
		return nil
	}

	var stackComponentVars schema.Context
	if err := decodeDependencyContext(stackComponentVarsSection, &stackComponentVars); err != nil {
		return fmt.Errorf(
			"decode vars for component %q in stack %q: %w",
			stackComponentName,
			stackName,
			err,
		)
	}

	result, err := getComponentDependenciesWithError(stackComponentMap, leftDelim)
	if err != nil {
		return fmt.Errorf("parse dependencies for component %q in stack %q: %w", stackComponentName, stackName, err)
	}
	componentDeps, settingsSection, depSource := result.dependencies, result.settingsSection, result.source
	for i := range componentDeps {
		dep := &componentDeps[i]
		if dep.Component == "" {
			continue
		}
		entry := dependencyIndexEntry{
			StackName:                 stackName,
			StackComponentName:        stackComponentName,
			StackComponentType:        stackComponentType,
			StackComponentMap:         stackComponentMap,
			StackComponentVarsSection: stackComponentVarsSection,
			StackComponentVars:        stackComponentVars,
			SettingsSection:           settingsSection,
			DepSource:                 depSource,
			DependsOn:                 *dep,
		}
		idx[dep.Component] = append(idx[dep.Component], entry)
	}
	return nil
}

// isAbstractOrDisabled checks if a component should be skipped during indexing.
func isAbstractOrDisabled(componentMap map[string]any, componentName string) bool {
	metadataSection, ok := componentMap["metadata"].(map[string]any)
	if !ok {
		return false
	}
	if metadataType, ok := metadataSection["type"].(string); ok && metadataType == "abstract" {
		return true
	}
	return !isComponentEnabled(metadataSection, componentName)
}

// An adapter output binding stays symbolic during revision comparison. Keep
// it in the raw vars and omit it from the concrete context used for matching.
func decodeDependencyContext(vars map[string]any, ctx *schema.Context) error {
	if isUnresolvedComponentOutput(vars["attributes"]) {
		vars = maps.Clone(vars)
		delete(vars, "attributes")
	}
	return mapstructure.Decode(vars, ctx)
}

func isUnresolvedComponentOutput(value any) bool {
	text, _ := value.(string)
	source, tagged := yamlsource.Decode(text)
	return tagged && source.ComponentOutput
}
