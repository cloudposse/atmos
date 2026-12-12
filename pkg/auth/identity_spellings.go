package auth

import (
	"sort"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// AlignIdentitySpellings returns layerAuth, a raw `auth` section, with the identities it spells several ways collapsed
// into one entry (see collapseIdentityVariants) and each identity renamed to the spelling used in inheritedAuth when the
// two names match case-insensitively but not exactly. Identity names are case-insensitive, so aligning a layer to the
// spellings it inherits lets a deep merge override the inherited entry under a single key, exactly as it would with
// identical spelling, instead of leaving `admin` next to `ADMIN` for later normalization to choose between.
//
// It returns layerAuth unchanged when nothing needs collapsing or renaming, and otherwise a copy, so the input is never
// mutated. A nil inheritedAuth only collapses. When inheritedAuth itself carries several spellings of one identity, the
// lexicographically smallest is used, so the result is deterministic.
func AlignIdentitySpellings(inheritedAuth, layerAuth map[string]any) map[string]any {
	defer perf.Track(nil, "auth.AlignIdentitySpellings")()

	layerAuth = collapseIdentityVariants(layerAuth)

	inheritedIdentities := nonEmptyIdentities(inheritedAuth)
	layerIdentities := nonEmptyIdentities(layerAuth)
	if inheritedIdentities == nil || layerIdentities == nil {
		return layerAuth
	}

	inheritedByLower := lowercaseSpellings(inheritedIdentities)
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
// kept as the key, and the variants are combined in sorted order with combineCanonicalIdentityEntries (fields merge,
// the identity is the default when any variant marks it, and a non-map first entry is kept as-is). It returns
// authSection unchanged when there is nothing to collapse, and otherwise a copy.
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
		combined := identities[names[0]]
		for _, name := range names[1:] {
			combined = combineCanonicalIdentityEntries(combined, identities[name])
		}
		collapsed[names[0]] = combined
	}
	return withIdentities(authSection, collapsed)
}

// nonEmptyIdentities returns the `identities` map of an auth section, or nil when it is missing, not a map, or empty.
func nonEmptyIdentities(authSection map[string]any) map[string]any {
	identities, ok := authSection[authLayerIdentitiesKey].(map[string]any)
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
	result[authLayerIdentitiesKey] = identities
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

// lowercaseSpellings maps each lowercased identity name to its spelling. When several spellings share a lowercase
// form, the lexicographically smallest is used, so the result is deterministic.
func lowercaseSpellings(identities map[string]any) map[string]string {
	byLower := make(map[string]string, len(identities))
	for name := range identities {
		lower := strings.ToLower(name)
		if existing, ok := byLower[lower]; !ok || name < existing {
			byLower[lower] = name
		}
	}
	return byLower
}
