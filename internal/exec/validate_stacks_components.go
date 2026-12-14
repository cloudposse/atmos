package exec

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// stackValidatedComponentFields maps the native component types whose provider checks run
// for every stack during `atmos validate stacks` to the fields those checks read. Invalid
// configuration is then reported by `validate stacks` instead of by the first command that
// uses the component.
var stackValidatedComponentFields = map[string][]string{
	cfg.HelmComponentType:       {cfg.ChartSectionName, cfg.HelmReleaseSectionName},
	cfg.KubernetesComponentType: {"provider"},
}

// componentSectionValidator validates one merged component section of a component type.
type componentSectionValidator func(componentType string, section map[string]any) error

// validateStackComponentsWithProviders runs the registered component providers' checks on
// the helm and kubernetes components of every stack manifest and returns one message per
// invalid component. The configured delimiters are the `templates.settings.delimiters` of
// atmos.yaml; a stack-level `settings.templates.settings.delimiters` overrides them.
func validateStackComponentsWithProviders(stacksMap map[string]any, configured []string) []string {
	return checkStackComponents(stacksMap, validateWithRegisteredProvider, configured)
}

// validateWithRegisteredProvider validates a component section with the provider registered
// for its type. A type without a registered provider is not checked.
func validateWithRegisteredProvider(componentType string, section map[string]any) error {
	provider, ok := component.GetProvider(componentType)
	if !ok {
		return nil
	}
	return provider.ValidateComponent(section)
}

// checkStackComponents validates every component of the types in
// stackValidatedComponentFields across all stack manifests, in a stable order.
func checkStackComponents(stacksMap map[string]any, validate componentSectionValidator, configured []string) []string {
	var messages []string
	for _, stackManifest := range slices.Sorted(maps.Keys(stacksMap)) {
		stackSection, ok := stacksMap[stackManifest].(map[string]any)
		if !ok {
			continue
		}
		componentsSection, ok := stackSection[cfg.ComponentsSectionName].(map[string]any)
		if !ok {
			continue
		}
		for _, componentType := range slices.Sorted(maps.Keys(stackValidatedComponentFields)) {
			typeSection, ok := componentsSection[componentType].(map[string]any)
			if !ok {
				continue
			}
			messages = append(messages, checkComponentsOfType(stackManifest, componentType, typeSection, validate, configured)...)
		}
	}
	return messages
}

// checkComponentsOfType validates the components of one type in one stack manifest.
func checkComponentsOfType(
	stackManifest, componentType string,
	typeSection map[string]any,
	validate componentSectionValidator,
	configured []string,
) []string {
	var messages []string
	for _, componentName := range slices.Sorted(maps.Keys(typeSection)) {
		section, ok := typeSection[componentName].(map[string]any)
		if !ok {
			continue
		}
		delims := componentTemplateDelimiters(section, configured)
		if hasUnresolvedFields(section, stackValidatedComponentFields[componentType], delims) {
			continue
		}
		if err := validate(componentType, section); err != nil {
			messages = append(messages, fmt.Sprintf("invalid %s component '%s' in the stack manifest '%s': %v",
				componentType, componentName, stackManifest, err))
		}
	}
	return messages
}

// componentTemplateDelimiters resolves the Go template delimiters stack rendering uses for a
// component: the stack-level `settings.templates.settings.delimiters`, then the configured
// `templates.settings.delimiters`, then the default pair. An invalid pair is reported by
// rendering, so it falls back to the default here.
func componentTemplateDelimiters(section map[string]any, configured []string) delimiters.Delimiters {
	pair := configured
	if stackLevel, ok := stackLevelDelimiters(section); ok {
		pair = stackLevel
	}
	parsed, err := delimiters.Parse(pair)
	if err != nil {
		return delimiters.Default()
	}
	return parsed
}

// stackLevelDelimiters reads `settings.templates.settings.delimiters` from a component section.
func stackLevelDelimiters(section map[string]any) ([]string, bool) {
	node := any(section)
	for _, key := range []string{cfg.SettingsSectionName, "templates", "settings", "delimiters"} {
		m, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		node, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	items, ok := node.([]any)
	if !ok {
		return nil, false
	}
	pair := make([]string, 0, len(items))
	for _, item := range items {
		text, isString := item.(string)
		if !isString {
			return nil, false
		}
		pair = append(pair, text)
	}
	return pair, true
}

// hasUnresolvedFields reports whether any of the given fields still holds a Go template or a
// YAML function. Stack manifests are validated before those are evaluated, so such values
// can only be checked when a command runs.
func hasUnresolvedFields(section map[string]any, fields []string, delims delimiters.Delimiters) bool {
	for _, field := range fields {
		if value, ok := section[field]; ok && hasUnresolvedValue(value, delims) {
			return true
		}
	}
	return false
}

// hasUnresolvedValue reports whether value, or any value nested in it, is a string holding a
// Go template (in the given delimiters) or a YAML function.
func hasUnresolvedValue(value any, delims delimiters.Delimiters) bool {
	switch typed := value.(type) {
	case string:
		return strings.Contains(typed, delims.Left) || strings.HasPrefix(strings.TrimSpace(typed), "!")
	case map[string]any:
		for _, nested := range typed {
			if hasUnresolvedValue(nested, delims) {
				return true
			}
		}
	case []any:
		for _, nested := range typed {
			if hasUnresolvedValue(nested, delims) {
				return true
			}
		}
	}
	return false
}
