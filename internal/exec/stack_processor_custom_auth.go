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
// Identity names are case-insensitive, so the component's identities are first aligned to the inherited spellings
// (auth.AlignIdentitySpellings). The deep merge then lets the component's entry override the inherited one under a
// single key, instead of leaving `admin: {default: false}` next to `ADMIN: {default: true}` for later normalization to
// choose between.
//
// The caller owns both maps (the inherited map is the already-merged base configuration and the component map is a
// deep copy), so only their `auth` entries are replaced. The auth.ClearSupersededAuthDefaults function returns copies
// of the layers it changes, so the components in the stack are never mutated.
func clearSupersededInheritedAuthDefaults(inherited, component map[string]any) {
	componentAuth, ok := component[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}
	// Collapse the component's own case variants even when nothing is inherited, so the resolved component never
	// carries two spellings of one identity.
	inheritedAuth, hasInheritedAuth := inherited[cfg.AuthSectionName].(map[string]any)
	componentAuth = auth.AlignIdentitySpellings(inheritedAuth, componentAuth)
	component[cfg.AuthSectionName] = componentAuth
	if !hasInheritedAuth {
		return
	}

	layers := auth.ClearSupersededAuthDefaults([]map[string]any{inheritedAuth, componentAuth})
	inherited[cfg.AuthSectionName] = layers[0]
}

// alignBaseAuthSpellings prepares a base's `auth` for merging into the configuration inherited so far: its own case
// variants are collapsed and its identities are renamed to the spellings already inherited. With several bases that
// spell one identity differently (`admin` in one, `ADMIN` in another), the later base then overrides the earlier one
// under a single key, exactly as it would with identical spelling.
//
// The caller owns base (a sanitized deep copy), so only its `auth` entry is replaced.
func alignBaseAuthSpellings(inherited, base map[string]any) {
	baseAuth, ok := base[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}
	inheritedAuth, _ := inherited[cfg.AuthSectionName].(map[string]any)
	base[cfg.AuthSectionName] = auth.AlignIdentitySpellings(inheritedAuth, baseAuth)
}
