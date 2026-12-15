package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/schema"
)

// storedAuthGlobal is a global auth configuration whose list fields would show a second application of it.
func storedAuthGlobal() *schema.AuthConfig {
	return &schema.AuthConfig{
		Providers: map[string]schema.Provider{
			"sso": {Kind: "aws/iam-identity-center", Region: "us-east-1", Tags: []string{"global"}},
		},
		Identities: map[string]schema.Identity{
			"admin": {Kind: "aws/permission-set", Provider: "sso", Tags: []string{"global"}},
		},
		IdentityCaseMap: map[string]string{"admin": "admin"},
	}
}

// TestMergeStoredComponentAuthFromConfig_AppliesTheGlobalLayerOnce verifies that a component auth section that
// already includes the atmos.yaml `auth` layer, as the stack processor stores it, is merged with the global
// configuration without applying that layer a second time under the append list merge strategy, and that a
// section that does not include it still appends.
func TestMergeStoredComponentAuthFromConfig_AppliesTheGlobalLayerOnce(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "append"}}
	stored := map[string]any{"auth": map[string]any{
		"providers":  map[string]any{"sso": map[string]any{"kind": "aws/iam-identity-center", "region": "us-east-1", "tags": []any{"global", "stack"}}},
		"identities": map[string]any{"admin": map[string]any{"kind": "aws/permission-set", "provider": "sso", "tags": []any{"global", "stack"}}},
	}}

	t.Run("stored section keeps each list entry once", func(t *testing.T) {
		merged, err := MergeStoredComponentAuthFromConfig(storedAuthGlobal(), stored, atmosConfig, "auth")
		require.NoError(t, err)
		assert.Equal(t, []string{"global", "stack"}, merged.Identities["admin"].Tags)
		assert.Equal(t, []string{"global", "stack"}, merged.Providers["sso"].Tags)
	})

	t.Run("a section without the global layer still appends", func(t *testing.T) {
		raw := map[string]any{"auth": map[string]any{
			"identities": map[string]any{"admin": map[string]any{"tags": []any{"stack"}}},
		}}
		merged, err := MergeComponentAuthFromConfig(storedAuthGlobal(), raw, atmosConfig, "auth")
		require.NoError(t, err)
		assert.Equal(t, []string{"global", "stack"}, merged.Identities["admin"].Tags)
	})

	t.Run("the global configuration is not modified", func(t *testing.T) {
		global := storedAuthGlobal()
		_, err := MergeStoredComponentAuthFromConfig(global, stored, atmosConfig, "auth")
		require.NoError(t, err)
		assert.Equal(t, []string{"global"}, global.Identities["admin"].Tags)
		assert.Equal(t, "append", atmosConfig.Settings.ListMergeStrategy)
	})

	t.Run("no component section returns the global configuration", func(t *testing.T) {
		merged, err := MergeStoredComponentAuthFromConfig(storedAuthGlobal(), map[string]any{}, atmosConfig, "auth")
		require.NoError(t, err)
		assert.Equal(t, []string{"global"}, merged.Identities["admin"].Tags)
	})
}

// TestMergeComponentAuthConfig_RealmSource verifies that only a realm the component itself sets is reported as
// a configured one: the realm of the global layer keeps its own source, derived or explicit.
func TestMergeComponentAuthConfig_RealmSource(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	tests := []struct {
		name       string
		global     schema.AuthConfig
		section    map[string]any
		wantRealm  string
		wantSource string
	}{
		{
			name:       "no component realm keeps the derived source",
			global:     schema.AuthConfig{Realm: "derived", RealmSource: realm.SourceConfigPath},
			section:    map[string]any{},
			wantRealm:  "derived",
			wantSource: realm.SourceConfigPath,
		},
		{
			name:       "an explicit component realm is a configured one",
			global:     schema.AuthConfig{Realm: "derived", RealmSource: realm.SourceConfigPath},
			section:    map[string]any{"realm": "custom"},
			wantRealm:  "custom",
			wantSource: realm.SourceConfig,
		},
		{
			name:       "a global environment realm carried in the section keeps its source",
			global:     schema.AuthConfig{Realm: "from-env", RealmSource: realm.SourceEnv},
			section:    map[string]any{"realm": "from-env"},
			wantRealm:  "from-env",
			wantSource: realm.SourceEnv,
		},
		{
			name:       "a different component realm overrides an environment realm as a configured one",
			global:     schema.AuthConfig{Realm: "from-env", RealmSource: realm.SourceEnv},
			section:    map[string]any{"realm": "custom"},
			wantRealm:  "custom",
			wantSource: realm.SourceConfig,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			global := tc.global
			merged, err := MergeComponentAuthConfig(atmosConfig, &global, tc.section)
			require.NoError(t, err)
			assert.Equal(t, tc.wantRealm, merged.Realm)
			assert.Equal(t, tc.wantSource, merged.RealmSource)
		})
	}
}

// TestRestoreComponentAuthMetadata_Realm verifies that a decoded component auth section regains the source of the
// project's realm, so a derived realm is not mistaken for a configured one.
func TestRestoreComponentAuthMetadata_Realm(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{Auth: schema.AuthConfig{Realm: "derived", RealmSource: realm.SourceConfigPath}}

	t.Run("an absent realm is the project's", func(t *testing.T) {
		authConfig := &schema.AuthConfig{}
		RestoreComponentAuthMetadata(authConfig, atmosConfig)
		assert.Equal(t, "derived", authConfig.Realm)
		assert.Equal(t, realm.SourceConfigPath, authConfig.RealmSource)
	})

	t.Run("a realm the component sets is a configured one", func(t *testing.T) {
		authConfig := &schema.AuthConfig{Realm: "custom"}
		RestoreComponentAuthMetadata(authConfig, atmosConfig)
		assert.Equal(t, "custom", authConfig.Realm)
		assert.Equal(t, realm.SourceConfig, authConfig.RealmSource)
	})

	t.Run("an explicit project realm carried in the section keeps its source", func(t *testing.T) {
		explicit := &schema.AtmosConfiguration{Auth: schema.AuthConfig{Realm: "from-env", RealmSource: realm.SourceEnv}}
		authConfig := &schema.AuthConfig{Realm: "from-env"}
		RestoreComponentAuthMetadata(authConfig, explicit)
		assert.Equal(t, realm.SourceEnv, authConfig.RealmSource)
	})
}
