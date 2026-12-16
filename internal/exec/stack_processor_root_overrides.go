package exec

import (
	"fmt"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The fields of one root-level overrides declaration: the manifest that declares it and its overrides.
const (
	rootOverridesSourceField    = "source"
	rootOverridesOverridesField = "overrides"
)

// rootOverridesPositionEnd ends a manifest's position in a declaration key. It sorts after the digits that
// start the position of an import, so a manifest's declaration sorts after the declarations of its imports,
// which it takes precedence over.
const rootOverridesPositionEnd = "~"

// rootOverridesDeclaration returns the root-level overrides a manifest declares, keyed by the manifest's
// position in the import tree. The keys of the declarations that reach a component sort in the order the
// declarations take precedence, lowest first, and a declaration keeps its key wherever it is recorded.
func rootOverridesDeclaration(position, source string, overrides map[string]any) map[string]any {
	if len(overrides) == 0 {
		return map[string]any{}
	}
	return map[string]any{
		position + rootOverridesPositionEnd: map[string]any{
			rootOverridesSourceField:    source,
			rootOverridesOverridesField: overrides,
		},
	}
}

// unionRootOverrides combines maps of declarations. A key names one declaration, so the maps are combined by
// key instead of being merged into each other.
func unionRootOverrides(declarations ...map[string]any) map[string]any {
	result := map[string]any{}
	for _, declaration := range declarations {
		maps.Copy(result, declaration)
	}
	return result
}

// forImport returns the chain that the import at ordinal receives: the same overrides, at the import's position.
func (c overridesChain) forImport(ordinal int) overridesChain {
	c.position += fmt.Sprintf("%05d.", ordinal)
	return c
}

// encodeRootOverrides encodes each declaration as a YAML string. A component records the encoded declarations
// that reach it, by key. A string replaces a string when the stack merge combines two declarations of the same
// component, so a declaration that reaches several of them is recorded once under every list merge strategy.
func encodeRootOverrides(declarations map[string]any) (map[string]any, error) {
	records := make(map[string]any, len(declarations))
	for key, declaration := range declarations {
		encoded, err := yaml.Marshal(declaration)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidOverridesSection, err)
		}
		records[key] = string(encoded)
	}
	return records, nil
}

// recordedRootOverrides decodes a component's recorded declarations in precedence order, lowest first. A
// declaration recorded at several positions, such as a manifest that is imported twice, is applied once, at
// its highest position.
func recordedRootOverrides(recorded any) ([]map[string]any, error) {
	records, _ := recorded.(map[string]any)
	keys := slices.Sorted(maps.Keys(records))
	seen := make(map[string]bool, len(keys))
	overrides := make([]map[string]any, 0, len(keys))
	for _, key := range slices.Backward(keys) {
		encoded, ok := records[key].(string)
		if !ok || seen[encoded] {
			continue
		}
		seen[encoded] = true
		var declaration map[string]any
		if err := yaml.Unmarshal([]byte(encoded), &declaration); err != nil {
			return nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidOverridesSection, err)
		}
		value, _ := declaration[rootOverridesOverridesField].(map[string]any)
		overrides = append(overrides, value)
	}
	slices.Reverse(overrides)
	return overrides, nil
}

// mergedRootOverrides merges a component's recorded declarations in precedence order.
func mergedRootOverrides(atmosConfig *schema.AtmosConfiguration, recorded any) (map[string]any, error) {
	declarations, err := recordedRootOverrides(recorded)
	if err != nil || len(declarations) == 0 {
		return nil, err
	}
	return m.Merge(atmosConfig, declarations)
}

// foldRootOverridesForBuiltInTypes folds the recorded root-level overrides into the `overrides` of the
// components of the built-in types without a type-level overrides chain, such as native Helm, Packer and
// Ansible components. It runs on the fully merged top-level manifest, so every declaration of a component is
// recorded, and before the type-level `helm.overrides`, which take precedence over the root-level overrides.
// Base components do not pass their `overrides` on to built-in components, so the fold does not wait for
// inheritance as it does for custom types.
func foldRootOverridesForBuiltInTypes(atmosConfig *schema.AtmosConfiguration, stackConfig map[string]any) error {
	components, _ := stackConfig[cfg.ComponentsSectionName].(map[string]any)
	for componentType, value := range components {
		typeComponents, ok := value.(map[string]any)
		if !ok || !builtInComponentTypes[componentType] {
			continue
		}
		for _, componentValue := range typeComponents {
			if component, ok := componentValue.(map[string]any); ok {
				if err := foldRootOverridesIntoComponent(atmosConfig, component); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// applyTypeOverrides applies the overrides that follow the merge of a manifest and its imports: at the top of
// the import tree, the recorded root-level overrides of the built-in types, then the type-level `helm.overrides`.
func applyTypeOverrides(atmosConfig *schema.AtmosConfiguration, chain overridesChain, stackConfig map[string]any, relativeFilePath string) error {
	if chain.position == "" {
		if err := foldRootOverridesForBuiltInTypes(atmosConfig, stackConfig); err != nil {
			return err
		}
	}
	return applyHelmTypeOverrides(atmosConfig, stackConfig, relativeFilePath)
}
