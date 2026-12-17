package exec

import (
	"fmt"
	"maps"
	"sort"
	"strings"

	cfg "github.com/cloudposse/atmos/pkg/config"
	functionpkg "github.com/cloudposse/atmos/pkg/function"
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
	// Plain `!store ...` strings are YAML functions only in editions that dispatch functions
	// automatically; with explicit tags (the current edition) they are literal data.
	explicitTags, err := u.ExplicitYAMLTags(atmosConfig)
	checker := &referenceChecker{atmosConfig: atmosConfig, leftDelim: leftDelim, plainStrings: err == nil && !explicitTags}

	var messages []string
	forEachComponentSection(stacksMap, func(ref *componentReference, componentMap map[string]any) {
		if message := checker.checkDependencies(ref, componentMap); message != "" {
			messages = append(messages, message)
		}
		messages = append(messages, checker.checkStoreReferences(ref, componentMap)...)
	})
	sort.Strings(messages)
	return messages
}

// forEachComponentSection calls visit for every non-abstract component section found in the
// stack manifests of stacksMap.
func forEachComponentSection(stacksMap map[string]any, visit func(ref *componentReference, componentMap map[string]any)) {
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
				visit(&componentReference{stackManifest: stackManifest, componentType: componentType, component: componentName}, componentMap)
			}
		}
	}
}

// referenceChecker holds the settings shared by the per-component reference checks.
type referenceChecker struct {
	atmosConfig *schema.AtmosConfiguration
	// leftDelim is the effective left template delimiter; values containing it are rendered later.
	leftDelim string
	// plainStrings reports whether plain `!store ...` strings count as YAML functions.
	plainStrings bool
}

// componentReference identifies one component instance in a stack manifest for messages.
type componentReference struct {
	stackManifest string
	componentType string
	component     string
}

func (r *componentReference) String() string {
	defer perf.Track(nil, "exec.componentReference.String")()

	return fmt.Sprintf("component '%s' (%s) in the stack manifest '%s'", r.component, r.componentType, r.stackManifest)
}

func isAbstractComponentSection(componentMap map[string]any) bool {
	metadata, ok := componentMap[cfg.MetadataSectionName].(map[string]any)
	return ok && IsComponentAbstract(metadata)
}

// checkDependencies parses the component's `dependencies.components` entries the
// same way the dependency graph does and reports the first parse failure.
func (c *referenceChecker) checkDependencies(ref *componentReference, componentMap map[string]any) string {
	depsSection, ok := componentMap[cfg.DependenciesSectionName].(map[string]any)
	if !ok {
		return ""
	}
	if _, hasComponents := depsSection["components"]; !hasComponents {
		return ""
	}
	depsSection = schema.DeferUnresolvedRequired(depsSection, c.leftDelim)
	depsSection = c.deferUnresolvedNames(depsSection)
	if _, err := schema.ParseComponentDependencies(depsSection, ref.componentType, ref.stackManifest); err != nil {
		return fmt.Sprintf("The %s has invalid 'dependencies.components': %v", ref, err)
	}
	return ""
}

// checkStoreReferences reports `!store`/`!store.get` functions in the component
// section that name a store missing from the `stores` section of atmos.yaml. Store names
// containing a template expression are resolved at describe time and are not checked.
func (c *referenceChecker) checkStoreReferences(ref *componentReference, componentMap map[string]any) []string {
	var messages []string
	seen := map[string]struct{}{}
	walkStringValues(componentMap, func(value string) {
		function, storeName := storeNameFromFunction(value, c.plainStrings)
		if storeName == "" || strings.Contains(storeName, c.leftDelim) {
			return
		}
		if _, defined := c.atmosConfig.StoresConfig[storeName]; defined {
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
// carries explicit YAML function tags as encoded sources; a plain `!store ...` string is
// recognized only when plainStrings is set (editions that dispatch functions automatically).
func storeNameFromFunction(value string, plainStrings bool) (string, string) {
	tag, args := splitYamlFunction(value, plainStrings)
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
// (when plainStrings is set) a plain function string, or empty strings when value is not a function call.
func splitYamlFunction(value string, plainStrings bool) (string, string) {
	if source, ok := yamlsource.Decode(value); ok {
		return source.Tag, strings.TrimSpace(source.Argument)
	}
	if !plainStrings {
		return "", ""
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

// deferUnresolvedNames drops a dependency entry's `name` when it or the entry's `component`
// is still unresolved (a template expression or a YAML function), so the name and component
// aliases are compared only once both are resolved. Literal names that differ from a literal
// `component` remain conflicts. The input section is not modified.
func (c *referenceChecker) deferUnresolvedNames(depsSection map[string]any) map[string]any {
	entries, ok := depsSection["components"].([]any)
	if !ok {
		return depsSection
	}
	cloned := make([]any, len(entries))
	changed := false
	for i, entry := range entries {
		cloned[i] = entry
		entryMap, isMap := entry.(map[string]any)
		if !isMap {
			continue
		}
		name, isString := entryMap["name"].(string)
		component, _ := entryMap["component"].(string)
		if !isString || component == "" || (!c.unresolved(name) && !c.unresolved(component)) {
			continue
		}
		withoutName := maps.Clone(entryMap)
		delete(withoutName, "name")
		cloned[i] = withoutName
		changed = true
	}
	if !changed {
		return depsSection
	}
	result := maps.Clone(depsSection)
	result["components"] = cloned
	return result
}

// unresolved reports whether value is resolved only later: it holds a template expression or
// a YAML function (an explicit tag, or a plain function string in editions that dispatch them).
// A plain string counts only when it starts with a registered function tag: runtime dispatch
// leaves any other `!...` string as it is, so it is compared as a literal.
func (c *referenceChecker) unresolved(value string) bool {
	if strings.Contains(value, c.leftDelim) {
		return true
	}
	if _, ok := yamlsource.Decode(value); ok {
		return true
	}
	if !c.plainStrings {
		return false
	}
	fields := strings.Fields(value)
	// IsValidYAMLTag also accepts a bare name (`env`), which runtime leaves as text, so require
	// the tag prefix too.
	if len(fields) == 0 || !strings.HasPrefix(fields[0], functionpkg.YAMLTagPrefix) {
		return false
	}
	return functionpkg.IsValidYAMLTag(fields[0])
}
