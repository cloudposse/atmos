package exec

import (
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
)

// clearSupersededInheritedAuthDefaults applies the "more specific default wins" rule to custom-type inheritance
// (container and emulator components): when the component's own `auth` marks an identity as `default: true`, the
// default markers inherited from its bases are cleared, so a single default survives the merge. The built-in component
// types get the same behavior from auth.ClearSupersededAuthDefaults in mergeComponentConfigurations.
//
// The inherited map is the already-merged base configuration owned by the caller; only its `auth` entry is replaced.
// The component and the auth layers it shares with other components are never mutated:
// auth.ClearSupersededAuthDefaults returns copies of the layers it changes.
func clearSupersededInheritedAuthDefaults(inherited, component map[string]any) {
	inheritedAuth, ok := inherited[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}
	componentAuth, ok := component[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}

	layers := auth.ClearSupersededAuthDefaults([]map[string]any{inheritedAuth, componentAuth})
	inherited[cfg.AuthSectionName] = layers[0]
}
