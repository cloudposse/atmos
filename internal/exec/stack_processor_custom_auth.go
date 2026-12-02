package exec

import (
	"sort"
	"strings"

	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
)

// authIdentitiesKey is the `identities` key inside an `auth` section.
const authIdentitiesKey = "identities"

// clearSupersededInheritedAuthDefaults applies the "more specific default wins" rule to custom-type inheritance
// (container and emulator components): when the component's own `auth` marks an identity as `default: true`, the
// default markers inherited from its bases are cleared, so a single default survives the merge. The built-in component
// types get the same behavior from auth.ClearSupersededAuthDefaults in mergeComponentConfigurations.
//
// Identity names are case-insensitive, so the component's identities are first renamed to the inherited spelling when
// they match case-insensitively (see alignIdentitySpellings). The deep merge then lets the component's entry override
// the inherited one under a single key, instead of leaving `admin: {default: false}` next to `ADMIN: {default: true}`
// for later normalization to choose between.
//
// The caller owns both maps (the inherited map is the already-merged base configuration and the component map is a
// deep copy), so only their `auth` entries are replaced. The auth.ClearSupersededAuthDefaults function returns copies
// of the layers it changes, so the components in the stack are never mutated.
func clearSupersededInheritedAuthDefaults(inherited, component map[string]any) {
	inheritedAuth, ok := inherited[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}
	componentAuth, ok := component[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}

	componentAuth = alignIdentitySpellings(inheritedAuth, componentAuth)
	component[cfg.AuthSectionName] = componentAuth

	layers := auth.ClearSupersededAuthDefaults([]map[string]any{inheritedAuth, componentAuth})
	inherited[cfg.AuthSectionName] = layers[0]
}

// alignIdentitySpellings returns componentAuth with each identity renamed to the spelling used in inheritedAuth when
// the two names match case-insensitively but not exactly. It returns componentAuth unchanged when nothing needs
// renaming, and otherwise a copy, so the input is never mutated.
//
// Renaming is deterministic. When the component itself declares several spellings of one inherited identity, the
// entry already using the inherited spelling wins, and otherwise the lexicographically smallest spelling does; the
// other entries are dropped.
func alignIdentitySpellings(inheritedAuth, componentAuth map[string]any) map[string]any {
	inheritedIdentities := nonEmptyIdentities(inheritedAuth)
	componentIdentities := nonEmptyIdentities(componentAuth)
	if inheritedIdentities == nil || componentIdentities == nil {
		return componentAuth
	}

	aligned, renamed := alignIdentityNames(inheritedIdentities, componentIdentities)
	if !renamed {
		return componentAuth
	}

	result := make(map[string]any, len(componentAuth))
	for key, value := range componentAuth {
		result[key] = value
	}
	result[authIdentitiesKey] = aligned
	return result
}

// nonEmptyIdentities returns the `identities` map of an auth section, or nil when it is missing, not a map, or empty.
func nonEmptyIdentities(authSection map[string]any) map[string]any {
	identities, ok := authSection[authIdentitiesKey].(map[string]any)
	if !ok || len(identities) == 0 {
		return nil
	}
	return identities
}

// alignIdentityNames renames the component's identities to their inherited spellings, in sorted order so the result is
// deterministic, and reports whether any identity was renamed.
func alignIdentityNames(inheritedIdentities, componentIdentities map[string]any) (map[string]any, bool) {
	inheritedByLower := inheritedSpellings(inheritedIdentities)

	names := make([]string, 0, len(componentIdentities))
	for name := range componentIdentities {
		names = append(names, name)
	}
	sort.Strings(names)

	aligned := make(map[string]any, len(componentIdentities))
	exact := make(map[string]bool, len(componentIdentities))
	renamed := false
	for _, name := range names {
		target := inheritedSpelling(name, inheritedIdentities, inheritedByLower)
		if target != name {
			renamed = true
		}
		if exact[target] {
			continue // The entry already using the inherited spelling wins.
		}
		if _, taken := aligned[target]; taken && target != name {
			continue // An earlier variant (in sorted order) already claimed this identity.
		}
		aligned[target] = componentIdentities[name]
		exact[target] = target == name
	}
	return aligned, renamed
}

// inheritedSpelling returns the inherited spelling of name when it matches an inherited identity case-insensitively
// but not exactly, and name itself otherwise.
func inheritedSpelling(name string, inheritedIdentities map[string]any, inheritedByLower map[string]string) string {
	if _, isExact := inheritedIdentities[name]; isExact {
		return name
	}
	if spelling, found := inheritedByLower[strings.ToLower(name)]; found {
		return spelling
	}
	return name
}

// inheritedSpellings maps each lowercased inherited identity name to its inherited spelling. When the inherited auth
// itself carries several spellings of one name, the lexicographically smallest is used, so the result is deterministic.
func inheritedSpellings(inheritedIdentities map[string]any) map[string]string {
	byLower := make(map[string]string, len(inheritedIdentities))
	for name := range inheritedIdentities {
		lower := strings.ToLower(name)
		if existing, ok := byLower[lower]; !ok || name < existing {
			byLower[lower] = name
		}
	}
	return byLower
}
