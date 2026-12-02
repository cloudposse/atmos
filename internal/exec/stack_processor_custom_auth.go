package exec

import (
	"sort"
	"strings"

	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
)

// Raw auth-section keys used by the custom-type inheritance helpers.
const (
	authIdentitiesKey = "identities"
	authDefaultKey    = "default"
)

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
	componentAuth, ok := component[cfg.AuthSectionName].(map[string]any)
	if !ok {
		return
	}
	// Collapse the component's own case variants even when nothing is inherited, so the resolved component never
	// carries two spellings of one identity.
	inheritedAuth, hasInheritedAuth := inherited[cfg.AuthSectionName].(map[string]any)
	componentAuth = alignIdentitySpellings(inheritedAuth, componentAuth)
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
	base[cfg.AuthSectionName] = alignIdentitySpellings(inheritedAuth, baseAuth)
}

// alignIdentitySpellings returns layerAuth with its case variants collapsed (see collapseIdentityVariants) and each
// identity renamed to the spelling used in inheritedAuth when the two names match case-insensitively but not exactly.
// It returns layerAuth unchanged when nothing needs collapsing or renaming, and otherwise a copy, so the input is never
// mutated. A nil inheritedAuth only collapses.
func alignIdentitySpellings(inheritedAuth, layerAuth map[string]any) map[string]any {
	layerAuth = collapseIdentityVariants(layerAuth)

	inheritedIdentities := nonEmptyIdentities(inheritedAuth)
	layerIdentities := nonEmptyIdentities(layerAuth)
	if inheritedIdentities == nil || layerIdentities == nil {
		return layerAuth
	}

	inheritedByLower := inheritedSpellings(inheritedIdentities)
	aligned := make(map[string]any, len(layerIdentities))
	renamed := false
	for name, value := range layerIdentities {
		target := inheritedSpelling(name, inheritedIdentities, inheritedByLower)
		renamed = renamed || target != name
		aligned[target] = value
	}
	if !renamed {
		return layerAuth
	}
	return withIdentities(layerAuth, aligned)
}

// collapseIdentityVariants folds identities whose names differ only in case into one entry, so a single auth layer
// never carries two spellings of one identity. The result is deterministic: the lexicographically smallest spelling is
// kept as the key, the variants' fields are combined in sorted order (a later spelling's field overrides an earlier
// one's), and the identity is the default when any variant marks it `default: true`. It returns authSection unchanged
// when there is nothing to collapse, and otherwise a copy.
func collapseIdentityVariants(authSection map[string]any) map[string]any {
	identities := nonEmptyIdentities(authSection)
	if identities == nil {
		return authSection
	}

	groups := make(map[string][]string, len(identities))
	for name := range identities {
		lower := strings.ToLower(name)
		groups[lower] = append(groups[lower], name)
	}
	if len(groups) == len(identities) {
		return authSection
	}

	collapsed := make(map[string]any, len(groups))
	for _, names := range groups {
		sort.Strings(names)
		collapsed[names[0]] = mergeIdentityVariants(identities, names)
	}
	return withIdentities(authSection, collapsed)
}

// mergeIdentityVariants combines the entries of one identity's spellings, given in sorted order. When any entry is not
// a map (for example an `!include` string), the first spelling's value is kept as-is.
func mergeIdentityVariants(identities map[string]any, names []string) any {
	if len(names) == 1 {
		return identities[names[0]]
	}

	merged := map[string]any{}
	isDefault := false
	for _, name := range names {
		entry, ok := identities[name].(map[string]any)
		if !ok {
			return identities[names[0]]
		}
		for key, value := range entry {
			merged[key] = value
		}
		isDefault = isDefault || entry[authDefaultKey] == true
	}
	if _, hasDefault := merged[authDefaultKey]; hasDefault {
		merged[authDefaultKey] = isDefault
	}
	return merged
}

// nonEmptyIdentities returns the `identities` map of an auth section, or nil when it is missing, not a map, or empty.
func nonEmptyIdentities(authSection map[string]any) map[string]any {
	identities, ok := authSection[authIdentitiesKey].(map[string]any)
	if !ok || len(identities) == 0 {
		return nil
	}
	return identities
}

// withIdentities returns a shallow copy of authSection with its `identities` replaced.
func withIdentities(authSection, identities map[string]any) map[string]any {
	result := make(map[string]any, len(authSection))
	for key, value := range authSection {
		result[key] = value
	}
	result[authIdentitiesKey] = identities
	return result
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
