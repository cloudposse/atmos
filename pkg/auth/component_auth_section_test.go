package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestGlobalAuthSectionForComponents(t *testing.T) {
	base := func(realmValue, source string) *schema.AuthConfig {
		return &schema.AuthConfig{
			Realm:       realmValue,
			RealmSource: source,
			Providers:   map[string]schema.Provider{"sso": {Kind: "aws/iam-identity-center", Region: "us-east-1"}},
			Identities:  map[string]schema.Identity{"dev": {Kind: "aws/permission-set", Default: true}},
		}
	}

	tests := []struct {
		name      string
		config    *schema.AuthConfig
		wantRealm string
	}{
		{name: "realm from auth.realm is kept", config: base("acme", realm.SourceConfig), wantRealm: "acme"},
		{name: "realm from ATMOS_AUTH_REALM is kept", config: base("ci-realm", realm.SourceEnv), wantRealm: "ci-realm"},
		{name: "realm derived from the atmos.yaml path is dropped", config: base("0123456789abcdef", realm.SourceConfigPath)},
		{name: "default realm is dropped", config: base("default", realm.SourceDefault)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			section, err := GlobalAuthSectionForComponents(tt.config)
			require.NoError(t, err)

			if tt.wantRealm == "" {
				assert.NotContains(t, section, "realm")
			} else {
				assert.Equal(t, tt.wantRealm, section["realm"])
			}
			identities, ok := section["identities"].(map[string]any)
			require.True(t, ok, "identities are converted to a plain map")
			dev, ok := identities["dev"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "aws/permission-set", dev["kind"])
			assert.Contains(t, section["providers"], "sso")
		})
	}

	t.Run("no providers or identities gives an empty section", func(t *testing.T) {
		section, err := GlobalAuthSectionForComponents(&schema.AuthConfig{Realm: "acme", RealmSource: realm.SourceConfig})
		require.NoError(t, err)
		assert.Empty(t, section)
	})

	t.Run("nil config gives an empty section", func(t *testing.T) {
		section, err := GlobalAuthSectionForComponents(nil)
		require.NoError(t, err)
		assert.Empty(t, section)
	})

	t.Run("the input config is not modified", func(t *testing.T) {
		cfg := base("0123456789abcdef", realm.SourceConfigPath)
		_, err := GlobalAuthSectionForComponents(cfg)
		require.NoError(t, err)
		assert.Equal(t, "0123456789abcdef", cfg.Realm)
	})
}

// TestGlobalAuthSectionForComponents_IntegrationsOnly verifies that global integrations are part of the stored
// global layer even without providers or identities, so a stack that sets repos on an integration of the same
// name extends the global repos instead of replacing them at runtime.
func TestGlobalAuthSectionForComponents_IntegrationsOnly(t *testing.T) {
	global := &schema.AuthConfig{Integrations: map[string]schema.Integration{
		"gh": {Kind: "github/sts", Spec: &schema.IntegrationSpec{Repos: []string{"acme/global"}}},
	}}

	section, err := GlobalAuthSectionForComponents(global)
	require.NoError(t, err)
	require.Contains(t, section, "integrations")

	appendConfig := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "append"}}
	stackAuth := map[string]any{"integrations": map[string]any{"gh": map[string]any{"spec": map[string]any{"repos": []any{"acme/stack"}}}}}
	stored, err := merge.Merge(appendConfig, []map[string]any{section, stackAuth})
	require.NoError(t, err)

	merged, err := MergeStoredComponentAuthFromConfig(global, map[string]any{"auth": stored}, appendConfig, "auth")
	require.NoError(t, err)
	require.NotNil(t, merged.Integrations["gh"].Spec)
	assert.Equal(t, []string{"acme/global", "acme/stack"}, merged.Integrations["gh"].Spec.Repos)
}
