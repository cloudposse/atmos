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
