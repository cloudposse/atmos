package component

import (
	"reflect"

	"github.com/cloudposse/atmos/pkg/perf"
)

// normalizedComponentConfig returns the fields that determine a component's
// effective configuration. Atmos adds the omitted fields while resolving a
// component; they identify the source manifest or describe output, rather than
// changing what the component executes.
func normalizedComponentConfig(componentConfig map[string]any) map[string]any {
	sourceSpecificFields := map[string]struct{}{
		"atmos_cli_config": {},
		"atmos_stack":      {},
		"stack":            {},
		"atmos_stack_file": {},
		"atmos_manifest":   {},
		"sources":          {},
		"imports":          {},
		"deps_all":         {},
		"deps":             {},
	}

	normalized := make(map[string]any, len(componentConfig))
	for key, value := range componentConfig {
		if _, sourceSpecific := sourceSpecificFields[key]; !sourceSpecific {
			normalized[key] = value
		}
	}

	return normalized
}

// ConfigsEqual reports whether every resolved candidate has the same
// effective component configuration. It intentionally disregards the parent
// stack file and other provenance-only fields so a component imported through
// multiple top-level manifests remains usable.
func ConfigsEqual(componentConfigs []map[string]any) bool {
	defer perf.Track(nil, "component.ConfigsEqual")()

	if len(componentConfigs) < 2 {
		return true
	}

	first := normalizedComponentConfig(componentConfigs[0])
	for _, componentConfig := range componentConfigs[1:] {
		if !reflect.DeepEqual(first, normalizedComponentConfig(componentConfig)) {
			return false
		}
	}

	return true
}
