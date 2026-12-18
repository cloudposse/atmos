package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAlignIdentitySpellings pins the deterministic renaming rules for case-variant identity names.
func TestAlignIdentitySpellings(t *testing.T) {
	marker := func(def bool) map[string]any { return map[string]any{"default": def} }
	identitiesOf := func(authSection map[string]any) map[string]any {
		identities, ok := authSection[authLayerIdentitiesKey].(map[string]any)
		require.True(t, ok)
		return identities
	}

	t.Run("renames a variant to the inherited spelling", func(t *testing.T) {
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"admin": marker(true)}}
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(true), "other": marker(false)}, "realm": "prod"}

		aligned := AlignIdentitySpellings(inherited, component)
		assert.Equal(t, map[string]any{"admin": marker(true), "other": marker(false)}, identitiesOf(aligned))
		assert.Equal(t, "prod", aligned["realm"], "non-identity keys are kept")
		assert.Contains(t, identitiesOf(component), "ADMIN", "the input is not mutated")
	})

	t.Run("variants within the layer collapse before renaming", func(t *testing.T) {
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"admin": marker(true)}}
		// The two spellings collapse into one entry (default: true wins) that is then renamed to the inherited spelling.
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(false), "admin": marker(true)}}

		assert.Equal(t, map[string]any{"admin": marker(true)}, identitiesOf(AlignIdentitySpellings(inherited, component)))
	})

	t.Run("an exact inherited spelling is kept after collapsing", func(t *testing.T) {
		// With an uppercase inherited spelling the collapsed entry keeps the exact spelling "ADMIN".
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(true)}}
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(true), "admin": marker(false)}}

		assert.Equal(t, map[string]any{"ADMIN": marker(true)}, identitiesOf(AlignIdentitySpellings(inherited, component)))
	})

	t.Run("two variants collapse onto one identity and the default survives", func(t *testing.T) {
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"admin": marker(false)}}
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"Admin": marker(false), "ADMIN": marker(true)}}

		assert.Equal(t, map[string]any{"admin": marker(true)}, identitiesOf(AlignIdentitySpellings(inherited, component)))
	})

	t.Run("inherited spellings resolve deterministically", func(t *testing.T) {
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"admin": marker(false), "Admin": marker(true)}}
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(true)}}

		assert.Equal(t, map[string]any{"Admin": marker(true)}, identitiesOf(AlignIdentitySpellings(inherited, component)))
	})

	t.Run("returns the input unchanged when nothing needs renaming", func(t *testing.T) {
		inherited := map[string]any{authLayerIdentitiesKey: map[string]any{"admin": marker(true)}}
		for name, component := range map[string]map[string]any{
			"same spelling":      {authLayerIdentitiesKey: map[string]any{"admin": marker(false)}},
			"unrelated identity": {authLayerIdentitiesKey: map[string]any{"operator": marker(true)}},
			"no identities":      {"realm": "prod"},
			"empty identities":   {authLayerIdentitiesKey: map[string]any{}},
			"non-map identities": {authLayerIdentitiesKey: "!include auth.yaml"},
		} {
			t.Run(name, func(t *testing.T) {
				aligned := AlignIdentitySpellings(inherited, component)
				assert.Equal(t, component, aligned)
			})
		}
	})

	t.Run("returns the input unchanged without inherited identities", func(t *testing.T) {
		component := map[string]any{authLayerIdentitiesKey: map[string]any{"ADMIN": marker(true)}}
		for name, inherited := range map[string]map[string]any{
			"no identities":    {"realm": "prod"},
			"empty identities": {authLayerIdentitiesKey: map[string]any{}},
		} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, component, AlignIdentitySpellings(inherited, component))
			})
		}
	})
}

// TestCollapseIdentityVariants pins the deterministic rule for several spellings of one identity in a single layer.
func TestCollapseIdentityVariants(t *testing.T) {
	t.Run("keeps the smallest spelling and combines fields in sorted order", func(t *testing.T) {
		authSection := map[string]any{"realm": "prod", authLayerIdentitiesKey: map[string]any{
			"admin":    map[string]any{"kind": "aws/user", "region": "us-east-1"},
			"ADMIN":    map[string]any{"region": "us-west-2", "default": false},
			"operator": map[string]any{"kind": "aws/user"},
		}}

		collapsed := collapseIdentityVariants(authSection)
		assert.Equal(t, "prod", collapsed["realm"])
		assert.Equal(t, map[string]any{
			// "ADMIN" < "admin": "admin" is applied last, so its region wins; no variant marks a default.
			"ADMIN":    map[string]any{"kind": "aws/user", "region": "us-east-1", "default": false},
			"operator": map[string]any{"kind": "aws/user"},
		}, collapsed[authLayerIdentitiesKey])
		assert.Len(t, authSection[authLayerIdentitiesKey], 3, "the input is not mutated")
	})

	t.Run("the identity is the default when any variant marks it", func(t *testing.T) {
		for _, identities := range []map[string]any{
			{"ADMIN": map[string]any{"default": true}, "admin": map[string]any{"default": false}},
			{"ADMIN": map[string]any{"default": false}, "admin": map[string]any{"default": true}},
		} {
			collapsed := collapseIdentityVariants(map[string]any{authLayerIdentitiesKey: identities})
			assert.Equal(t, map[string]any{"ADMIN": map[string]any{"default": true}}, collapsed[authLayerIdentitiesKey])
		}
	})

	t.Run("a variant without a default marker does not add one", func(t *testing.T) {
		collapsed := collapseIdentityVariants(map[string]any{authLayerIdentitiesKey: map[string]any{
			"Admin": map[string]any{"kind": "aws/user"},
			"admin": map[string]any{"region": "us-east-2"},
		}})
		assert.Equal(t, map[string]any{"Admin": map[string]any{"kind": "aws/user", "region": "us-east-2"}}, collapsed[authLayerIdentitiesKey])
	})

	t.Run("a non-map variant keeps the smallest spelling's value", func(t *testing.T) {
		collapsed := collapseIdentityVariants(map[string]any{authLayerIdentitiesKey: map[string]any{
			"ADMIN": "!include identities/admin.yaml",
			"admin": map[string]any{"default": true},
		}})
		assert.Equal(t, map[string]any{"ADMIN": "!include identities/admin.yaml"}, collapsed[authLayerIdentitiesKey])
	})

	t.Run("returns the input unchanged when there is nothing to collapse", func(t *testing.T) {
		for name, authSection := range map[string]map[string]any{
			"distinct names":   {authLayerIdentitiesKey: map[string]any{"admin": map[string]any{}, "operator": map[string]any{}}},
			"no identities":    {"realm": "prod"},
			"empty identities": {authLayerIdentitiesKey: map[string]any{}},
		} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, authSection, collapseIdentityVariants(authSection))
			})
		}
	})
}
