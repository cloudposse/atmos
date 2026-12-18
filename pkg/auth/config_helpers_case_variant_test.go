package auth

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// caseVariantGlobalAuth defines `admin` and a global default `operator`, with the case map Atmos builds while loading
// atmos.yaml (identity names are case-insensitive).
func caseVariantGlobalAuth() *schema.AuthConfig {
	return &schema.AuthConfig{
		Identities: map[string]schema.Identity{
			"admin":    {Kind: "aws/user"},
			"operator": {Kind: "aws/user", Default: true},
		},
		IdentityCaseMap: map[string]string{"admin": "admin", "operator": "operator"},
	}
}

// mergedDefaultIdentityNames returns the sorted names of the identities marked as default in a merged auth config.
func mergedDefaultIdentityNames(config *schema.AuthConfig) []string {
	names := []string{}
	for name := range config.Identities {
		if config.Identities[name].Default {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// TestMergeComponentAuthConfig_CaseVariantMarkersAreDeterministic covers a single auth layer that selects one global
// identity under several spellings with conflicting `default` markers. Normalization canonicalizes every spelling to
// the global name; it must combine them deterministically (the identity is the default when any spelling marks it)
// instead of keeping whichever marker map iteration visits last.
func TestMergeComponentAuthConfig_CaseVariantMarkersAreDeterministic(t *testing.T) {
	tests := []struct {
		name         string
		identities   map[string]any
		wantDefaults []string
	}{
		{
			name: "conflicting markers: the default wins",
			identities: map[string]any{
				"admin": map[string]any{"default": false},
				"ADMIN": map[string]any{"default": true},
			},
			wantDefaults: []string{"admin"},
		},
		{
			name: "conflicting markers in the other spelling order",
			identities: map[string]any{
				"ADMIN": map[string]any{"default": false},
				"Admin": map[string]any{"default": true},
			},
			wantDefaults: []string{"admin"},
		},
		{
			name: "all markers false keep the global default",
			identities: map[string]any{
				"admin": map[string]any{"default": false},
				"ADMIN": map[string]any{"default": false},
			},
			wantDefaults: []string{"operator"},
		},
		{
			name: "a marker and a full entry for the same identity",
			identities: map[string]any{
				"admin": map[string]any{"kind": "aws/user", "default": false},
				"ADMIN": map[string]any{"default": true},
			},
			wantDefaults: []string{"admin"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Repeat to catch any dependence on map iteration order.
			for range 100 {
				identities := make(map[string]any, len(tt.identities))
				for name, value := range tt.identities {
					identities[name] = value
				}
				merged, err := MergeComponentAuthConfig(&schema.AtmosConfiguration{}, caseVariantGlobalAuth(), map[string]any{"identities": identities})
				require.NoError(t, err)
				require.Equal(t, tt.wantDefaults, mergedDefaultIdentityNames(merged))
			}
		})
	}
}

// TestNormalizeComponentIdentityDefaultMarkers_CaseVariants pins the combining rule at the normalization step itself.
func TestNormalizeComponentIdentityDefaultMarkers_CaseVariants(t *testing.T) {
	globalAuth := caseVariantGlobalAuth()

	t.Run("combines markers onto the global spelling", func(t *testing.T) {
		for range 100 {
			componentAuth := map[string]any{"identities": map[string]any{
				"admin": map[string]any{"default": false},
				"ADMIN": map[string]any{"default": true},
			}}
			normalized, err := normalizeComponentIdentityDefaultMarkers(globalAuth, componentAuth)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"admin": map[string]any{"default": true}}, normalized["identities"])
		}
	})

	t.Run("combines a full entry with a marker and keeps the entry's fields", func(t *testing.T) {
		for range 100 {
			componentAuth := map[string]any{"identities": map[string]any{
				"admin": map[string]any{"kind": "aws/user", "default": false},
				"ADMIN": map[string]any{"default": true},
			}}
			normalized, err := normalizeComponentIdentityDefaultMarkers(globalAuth, componentAuth)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"admin": map[string]any{"kind": "aws/user", "default": true}}, normalized["identities"])
		}
	})

	t.Run("a non-map entry for the same identity keeps the first spelling's value", func(t *testing.T) {
		componentAuth := map[string]any{"identities": map[string]any{
			"admin": "!include identities/admin.yaml",
			"ADMIN": map[string]any{"default": true},
		}}
		normalized, err := normalizeComponentIdentityDefaultMarkers(globalAuth, componentAuth)
		require.NoError(t, err)
		// "ADMIN" sorts before "admin", so the canonicalized marker is stored first and kept.
		assert.Equal(t, map[string]any{"admin": map[string]any{"default": true}}, normalized["identities"])
	})

	t.Run("distinct identities are unchanged and the input is not mutated", func(t *testing.T) {
		identities := map[string]any{
			"ADMIN":    map[string]any{"default": true},
			"operator": map[string]any{"default": false},
		}
		normalized, err := normalizeComponentIdentityDefaultMarkers(globalAuth, map[string]any{"identities": identities})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"admin":    map[string]any{"default": true},
			"operator": map[string]any{"default": false},
		}, normalized["identities"])
		assert.Contains(t, identities, "ADMIN", "the input is not mutated")
	})
}

// TestMergeComponentAuthConfig_CaseVariantPartialOverrides covers component entries that are partial overrides (more
// than a bare `default` marker) of a global identity, spelled differently from atmos.yaml. Every entry that resolves to
// a global identity case-insensitively must merge into that identity, so the result never gains a second,
// differently-cased identity that lacks the global identity's `kind` and credentials.
func TestMergeComponentAuthConfig_CaseVariantPartialOverrides(t *testing.T) {
	tests := []struct {
		name        string
		identities  map[string]any
		wantDefault []string
		wantAlias   string
	}{
		{
			name: "partial override and default marker under different spellings",
			identities: map[string]any{
				"admin": map[string]any{"alias": "local", "default": false},
				"ADMIN": map[string]any{"default": true},
			},
			wantDefault: []string{"admin"},
			wantAlias:   "local",
		},
		{
			name: "partial override under a non-global spelling",
			identities: map[string]any{
				"ADMIN": map[string]any{"alias": "local"},
			},
			wantDefault: []string{"operator"},
			wantAlias:   "local",
		},
		{
			name: "partial override with its own default under a non-global spelling",
			identities: map[string]any{
				"Admin": map[string]any{"alias": "local", "default": true},
			},
			wantDefault: []string{"admin"},
			wantAlias:   "local",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 100 {
				identities := make(map[string]any, len(tt.identities))
				for name, value := range tt.identities {
					identities[name] = value
				}
				merged, err := MergeComponentAuthConfig(&schema.AtmosConfiguration{}, caseVariantGlobalAuth(), map[string]any{"identities": identities})
				require.NoError(t, err)

				require.ElementsMatch(t, []string{"admin", "operator"}, identityKeys(merged), "no differently-cased identity may be created")
				admin := merged.Identities["admin"]
				assert.Equal(t, "aws/user", admin.Kind, "the global identity's kind is kept")
				assert.Equal(t, tt.wantAlias, admin.Alias, "the partial override reaches the global identity")
				require.Equal(t, tt.wantDefault, mergedDefaultIdentityNames(merged))
			}
		})
	}

	t.Run("an identity unknown to atmos.yaml keeps its own spelling", func(t *testing.T) {
		merged, err := MergeComponentAuthConfig(&schema.AtmosConfiguration{}, caseVariantGlobalAuth(), map[string]any{"identities": map[string]any{
			"LocalOnly": map[string]any{"kind": "aws/user", "default": true},
		}})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"admin", "operator", "LocalOnly"}, identityKeys(merged))
		assert.Equal(t, []string{"LocalOnly"}, mergedDefaultIdentityNames(merged))
	})
}

// identityKeys returns the identity names in a merged auth config.
func identityKeys(config *schema.AuthConfig) []string {
	keys := make([]string, 0, len(config.Identities))
	for name := range config.Identities {
		keys = append(keys, name)
	}
	return keys
}

// TestCombineCanonicalIdentityEntries_NestedFields covers entries for one identity under several spellings that set
// different keys of the same map-valued field. Map fields merge recursively, scalars and lists keep last-wins in sorted
// spelling order, the `default` marker keeps the any-true rule, and neither input is mutated.
func TestCombineCanonicalIdentityEntries_NestedFields(t *testing.T) {
	first := map[string]any{
		"credentials": map[string]any{"access_key_id": "AKIAEXAMPLE"},
		"principal":   map[string]any{"name": "Admin", "account": map[string]any{"id": "111111111111"}},
		"alias":       "first",
		"tags":        []any{"a"},
		"default":     true,
	}
	second := map[string]any{
		"credentials": map[string]any{"secret_access_key": "example-secret"},
		"principal":   map[string]any{"account": map[string]any{"name": "prod"}},
		// Map-valued field present only in second: exercises the non-collision copy path.
		"spec":    map[string]any{"region": "us-east-2", "options": map[string]any{"duration": "1h"}},
		"alias":   "second",
		"tags":    []any{"b"},
		"default": false,
	}

	combined, ok := combineCanonicalIdentityEntries(first, second).(map[string]any)
	require.True(t, ok)

	assert.Equal(t, map[string]any{"access_key_id": "AKIAEXAMPLE", "secret_access_key": "example-secret"}, combined["credentials"],
		"map-valued fields merge instead of the later spelling replacing them")
	assert.Equal(t, map[string]any{
		"name":    "Admin",
		"account": map[string]any{"id": "111111111111", "name": "prod"},
	}, combined["principal"], "nested maps merge recursively")
	assert.Equal(t, map[string]any{"region": "us-east-2", "options": map[string]any{"duration": "1h"}}, combined["spec"],
		"a map-valued field present in only one spelling is kept")
	assert.Equal(t, "second", combined["alias"], "scalars keep last-wins")
	assert.Equal(t, []any{"b"}, combined["tags"], "lists keep last-wins")
	assert.Equal(t, true, combined["default"], "the default marker keeps the any-true rule")

	// The merge did not modify its inputs.
	assert.Equal(t, map[string]any{"access_key_id": "AKIAEXAMPLE"}, first["credentials"])
	assert.Equal(t, map[string]any{"id": "111111111111"}, first["principal"].(map[string]any)["account"])
	assert.Equal(t, map[string]any{"secret_access_key": "example-secret"}, second["credentials"])

	// Source -> result: mutating the inputs after the merge does not reach the result, for merged maps (credentials,
	// principal.account) and for maps copied from only one input (spec, spec.options).
	first["credentials"].(map[string]any)["access_key_id"] = "mutated-source"
	first["principal"].(map[string]any)["account"].(map[string]any)["id"] = "mutated-source"
	second["credentials"].(map[string]any)["secret_access_key"] = "mutated-source"
	second["principal"].(map[string]any)["account"].(map[string]any)["name"] = "mutated-source"
	second["spec"].(map[string]any)["region"] = "mutated-source"
	second["spec"].(map[string]any)["options"].(map[string]any)["duration"] = "mutated-source"
	assert.Equal(t, map[string]any{"access_key_id": "AKIAEXAMPLE", "secret_access_key": "example-secret"}, combined["credentials"])
	assert.Equal(t, map[string]any{"id": "111111111111", "name": "prod"}, combined["principal"].(map[string]any)["account"])
	assert.Equal(t, map[string]any{"region": "us-east-2", "options": map[string]any{"duration": "1h"}}, combined["spec"])

	// Result -> source: mutating the combined maps does not reach the inputs.
	combined["credentials"].(map[string]any)["access_key_id"] = "mutated-result"
	combined["principal"].(map[string]any)["account"].(map[string]any)["id"] = "mutated-result"
	combined["spec"].(map[string]any)["options"].(map[string]any)["duration"] = "mutated-result"
	assert.Equal(t, "mutated-source", first["credentials"].(map[string]any)["access_key_id"])
	assert.Equal(t, "mutated-source", first["principal"].(map[string]any)["account"].(map[string]any)["id"])
	assert.Equal(t, "mutated-source", second["spec"].(map[string]any)["options"].(map[string]any)["duration"])

	t.Run("a map field overriding a scalar, and a scalar overriding a map, is last-wins", func(t *testing.T) {
		combined, ok := combineCanonicalIdentityEntries(
			map[string]any{"spec": "!include spec.yaml", "via": map[string]any{"provider": "sso"}},
			map[string]any{"spec": map[string]any{"region": "us-east-2"}, "via": "none"},
		).(map[string]any)
		require.True(t, ok)
		assert.Equal(t, map[string]any{"region": "us-east-2"}, combined["spec"])
		assert.Equal(t, "none", combined["via"])
	})
}

// TestMergeComponentAuthConfig_CaseVariantNestedCredentials runs the review scenario end to end: two spellings of the
// global `admin` set different credential keys, and both keys reach the merged identity every time.
func TestMergeComponentAuthConfig_CaseVariantNestedCredentials(t *testing.T) {
	for range 100 {
		merged, err := MergeComponentAuthConfig(&schema.AtmosConfiguration{}, caseVariantGlobalAuth(), map[string]any{"identities": map[string]any{
			"ADMIN": map[string]any{"credentials": map[string]any{"access_key_id": "AKIAEXAMPLE"}},
			"admin": map[string]any{"credentials": map[string]any{"secret_access_key": "example-secret"}},
		}})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"admin", "operator"}, identityKeys(merged))
		assert.Equal(t, "aws/user", merged.Identities["admin"].Kind)
		assert.Equal(t, "AKIAEXAMPLE", merged.Identities["admin"].Credentials["access_key_id"])
		assert.Equal(t, "example-secret", merged.Identities["admin"].Credentials["secret_access_key"])
	}
}
