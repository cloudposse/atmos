package exec

import (
	"fmt"
	"sort"
	"strings"

	cfg "github.com/cloudposse/atmos/pkg/config"
	fnparser "github.com/cloudposse/atmos/pkg/function/parser"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// validateComponentReferences statically checks references inside every non-abstract
// component of the processed stacks that the stack schema cannot express but that make
// `describe` and the dependency graph commands fail later:
//
//   - `dependencies.components` entries that cannot be parsed, for example an entry whose
//     `name` and `component` name different components.
//   - `!store` and `!store.get` functions that name a store not defined in the `stores`
//     section of atmos.yaml.
//
// It returns one human-readable message per finding, sorted for stable output.
func validateComponentReferences(atmosConfig *schema.AtmosConfiguration, stacksMap map[string]any) []string {
	defer perf.Track(atmosConfig, "exec.validateComponentReferences")()

	leftDelim, _ := tags.TemplateDelims(atmosConfig.Templates.Settings.Delimiters)
	var messages []string
	for stackManifest, stackSection := range stacksMap {
		stackMap, ok := stackSection.(map[string]any)
		if !ok {
			continue
		}
		componentsSection, ok := stackMap[cfg.ComponentsSectionName].(map[string]any)
		if !ok {
			continue
		}
		for componentType, typeSection := range componentsSection {
			typeMap, ok := typeSection.(map[string]any)
			if !ok {
				continue
			}
			for componentName, componentSection := range typeMap {
				componentMap, ok := componentSection.(map[string]any)
				if !ok || isAbstractComponentSection(componentMap) {
					continue
				}
				ref := componentReference{stackManifest: stackManifest, componentType: componentType, component: componentName}
				if message := checkComponentDependencies(&ref, componentMap, leftDelim); message != "" {
					messages = append(messages, message)
				}
				messages = append(messages, checkComponentStoreReferences(atmosConfig, &ref, componentMap)...)
			}
		}
	}
	sort.Strings(messages)
	return messages
}

// componentReference identifies one component instance in a stack manifest for messages.
type componentReference struct {
	stackManifest string
	componentType string
	component     string
}

func (r *componentReference) String() string {
	return fmt.Sprintf("component '%s' (%s) in the stack manifest '%s'", r.component, r.componentType, r.stackManifest)
}

func isAbstractComponentSection(componentMap map[string]any) bool {
	metadata, ok := componentMap[cfg.MetadataSectionName].(map[string]any)
	return ok && IsComponentAbstract(metadata)
}

// checkComponentDependencies parses the component's `dependencies.components` entries the
// same way the dependency graph does and reports the first parse failure.
func checkComponentDependencies(ref *componentReference, componentMap map[string]any, leftDelim string) string {
	depsSection, ok := componentMap[cfg.DependenciesSectionName].(map[string]any)
	if !ok {
		return ""
	}
	if _, hasComponents := depsSection["components"]; !hasComponents {
		return ""
	}
	depsSection = schema.DeferUnresolvedRequired(depsSection, leftDelim)
	if _, err := schema.ParseComponentDependencies(depsSection, ref.componentType, ref.stackManifest); err != nil {
		return fmt.Sprintf("The %s has invalid 'dependencies.components': %v", ref, err)
	}
	return ""
}

// checkComponentStoreReferences reports `!store`/`!store.get` functions in the component
// section that name a store missing from the `stores` section of atmos.yaml. Store names
// containing a template expression are resolved at describe time and are not checked.
func checkComponentStoreReferences(atmosConfig *schema.AtmosConfiguration, ref *componentReference, componentMap map[string]any) []string {
	var messages []string
	seen := map[string]struct{}{}
	walkStringValues(componentMap, func(value string) {
		function, storeName := storeNameFromFunction(value)
		if storeName == "" || strings.Contains(storeName, "{{") {
			return
		}
		if _, defined := atmosConfig.StoresConfig[storeName]; defined {
			return
		}
		key := function + "\x00" + storeName
		if _, done := seen[key]; done {
			return
		}
		seen[key] = struct{}{}
		messages = append(messages, fmt.Sprintf(
			"The %s uses '%s' with the store '%s', which is not defined in the 'stores' section of atmos.yaml",
			ref, function, storeName,
		))
	})
	return messages
}

// storeNameFromFunction returns the YAML function tag and the store it names when value is
// a `!store` or `!store.get` function call, or empty strings otherwise (including when the
// arguments cannot be parsed, which describe reports with its own error). The stack loader
// carries explicit YAML function tags as encoded sources; a plain `!store ...` string (for
// example one produced by a template) is recognized as well.
func storeNameFromFunction(value string) (string, string) {
	tag, args := splitYamlFunction(value)
	switch tag {
	case u.AtmosYamlFuncStoreGet:
		parsed, err := fnparser.ParseStoreGet(args)
		if err != nil {
			return "", ""
		}
		return tag, parsed.Store
	case u.AtmosYamlFuncStore:
		parsed, err := fnparser.ParseStore(args)
		if err != nil {
			return "", ""
		}
		return tag, parsed.Store
	default:
		return "", ""
	}
}

// splitYamlFunction returns the YAML function tag and its arguments for an encoded source or
// a plain function string, or empty strings when value is not a function call.
func splitYamlFunction(value string) (string, string) {
	if source, ok := yamlsource.Decode(value); ok {
		return source.Tag, strings.TrimSpace(source.Argument)
	}
	trimmed := strings.TrimSpace(value)
	for _, tag := range []string{u.AtmosYamlFuncStoreGet, u.AtmosYamlFuncStore} {
		if strings.HasPrefix(trimmed, tag+" ") {
			return tag, strings.TrimSpace(strings.TrimPrefix(trimmed, tag))
		}
	}
	return "", ""
}

// walkStringValues calls visit for every string value nested in value (maps and slices).
func walkStringValues(value any, visit func(string)) {
	switch v := value.(type) {
	case string:
		visit(v)
	case map[string]any:
		for _, nested := range v {
			walkStringValues(nested, visit)
		}
	case []any:
		for _, nested := range v {
			walkStringValues(nested, visit)
		}
	}
}
