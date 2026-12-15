package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	cfg "github.com/cloudposse/atmos/pkg/config"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// provenanceAtmosConfig is a project whose atmos.yaml `auth` section has list fields, merged with the append
// strategy, so a second application of the global layer shows as a repeated entry.
func provenanceAtmosConfig(realmValue, realmSource string) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{
		Settings: schema.AtmosSettings{ListMergeStrategy: "append"},
		Auth: schema.AuthConfig{
			Realm:       realmValue,
			RealmSource: realmSource,
			Providers: map[string]schema.Provider{
				"sso": {Kind: "aws/iam-identity-center", Region: "us-east-1", Tags: []string{"global"}},
			},
			Identities: map[string]schema.Identity{
				"admin": {Kind: "aws/permission-set", Provider: "sso", Default: true, Tags: []string{"global"}},
				"dev":   {Kind: "aws/permission-set", Provider: "sso", Tags: []string{"global"}},
			},
			IdentityCaseMap: map[string]string{"admin": "admin", "dev": "dev"},
		},
	}
}

// globalAuthAsMap converts the global auth configuration the way the stack processor does.
func globalAuthAsMap(t *testing.T, atmosConfig *schema.AtmosConfiguration) map[string]any {
	t.Helper()
	converted, err := auth.GlobalAuthSectionForComponents(&atmosConfig.Auth)
	require.NoError(t, err)
	return converted
}

// componentFetcher returns a component config fetcher that answers with the given section or error.
func componentFetcher(component map[string]any, failure error) componentConfigFetcher {
	return func(*ExecuteDescribeComponentParams) (map[string]any, error) { return component, failure }
}

// storedAuth returns the auth section the stack processor stores for a component with the given stack layer.
func storedAuth(t *testing.T, atmosConfig *schema.AtmosConfiguration, layer map[string]any) (map[string]any, *m.DeferredMergeContext) {
	t.Helper()
	stored, ctx, err := processAuthConfig(atmosConfig, globalAuthAsMap(t, atmosConfig), []map[string]any{layer})
	require.NoError(t, err)
	return stored, ctx
}

// TestStoredAuthIsNotMergedWithTheGlobalLayerTwice verifies that the auth configuration built at runtime from a
// stored component section lists each identity and provider entry once under the append strategy, for the
// Terraform path and for the consumers every other component type uses, and that describe output still shows
// the identities of atmos.yaml.
func TestStoredAuthIsNotMergedWithTheGlobalLayerTwice(t *testing.T) {
	atmosConfig := provenanceAtmosConfig("derived", realm.SourceConfigPath)
	layer := map[string]any{
		"identities": map[string]any{"admin": map[string]any{"tags": []any{"stack"}}},
		"providers":  map[string]any{"sso": map[string]any{"tags": []any{"stack"}}},
	}
	stored, _ := storedAuth(t, atmosConfig, layer)

	identities, _ := stored["identities"].(map[string]any)
	assert.Contains(t, identities, "admin", "describe output keeps the identities of atmos.yaml")
	assert.Contains(t, identities, "dev")

	component := map[string]any{cfg.AuthSectionName: stored}
	fetcher := componentFetcher(component, nil)

	t.Run("terraform path", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", ComponentType: cfg.TerraformComponentType}
		merged, err := getMergedAuthConfigWithFetcher(atmosConfig, info, fetcher)
		require.NoError(t, err)
		assert.Equal(t, []string{"global", "stack"}, merged.Identities["admin"].Tags)
		assert.Equal(t, []string{"global"}, merged.Identities["dev"].Tags)
		assert.Equal(t, []string{"global", "stack"}, merged.Providers["sso"].Tags)
	})

	t.Run("a failed component lookup falls back to the global configuration", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", ComponentType: cfg.TerraformComponentType}
		merged, err := getMergedAuthConfigWithFetcher(atmosConfig, info, componentFetcher(nil, errors.New("lookup failed")))
		require.NoError(t, err)
		assert.Equal(t, []string{"global"}, merged.Identities["admin"].Tags)
	})

	t.Run("other component types", func(t *testing.T) {
		merged, err := auth.MergeStoredComponentAuthFromConfig(&atmosConfig.Auth, component, atmosConfig, cfg.AuthSectionName)
		require.NoError(t, err)
		assert.Equal(t, []string{"global", "stack"}, merged.Identities["admin"].Tags)
		assert.Equal(t, []string{"global", "stack"}, merged.Providers["sso"].Tags)
	})
}

// TestStoredAuthRealmSource verifies that a realm derived for the project is not stored in a component's auth
// section, so it is not later reported as a configured realm, while a realm that atmos.yaml or the component
// sets explicitly is.
func TestStoredAuthRealmSource(t *testing.T) {
	tests := []struct {
		name       string
		realm      string
		source     string
		layer      map[string]any
		wantStored any
		wantRealm  string
		wantSource string
	}{
		{"derived realm is not stored", "derived", realm.SourceConfigPath, map[string]any{}, nil, "derived", realm.SourceConfigPath},
		{"default realm is not stored", "default", realm.SourceDefault, map[string]any{}, nil, "default", realm.SourceDefault},
		{"explicit global realm is stored", "from-config", realm.SourceConfig, map[string]any{}, "from-config", "from-config", realm.SourceConfig},
		{"environment realm keeps its source", "from-env", realm.SourceEnv, map[string]any{}, "from-env", "from-env", realm.SourceEnv},
		{"explicit component realm is configured", "derived", realm.SourceConfigPath, map[string]any{"realm": "custom"}, "custom", "custom", realm.SourceConfig},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			atmosConfig := provenanceAtmosConfig(tc.realm, tc.source)
			stored, _ := storedAuth(t, atmosConfig, tc.layer)
			assert.Equal(t, tc.wantStored, stored["realm"])

			fetcher := componentFetcher(map[string]any{cfg.AuthSectionName: stored}, nil)
			info := &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", ComponentType: cfg.TerraformComponentType}
			merged, err := getMergedAuthConfigWithFetcher(atmosConfig, info, fetcher)
			require.NoError(t, err)
			assert.Equal(t, tc.wantRealm, merged.Realm)
			assert.Equal(t, tc.wantSource, merged.RealmSource)
		})
	}
}

// TestResolvedDefaultIdentityClearsTheGlobalDefault verifies that a component identity whose `default` is a
// function that resolves to true takes over from the default identity of atmos.yaml, as a literal `true` does,
// and that one that resolves to false leaves the global default alone. The static case is settled when the
// layers merge; a function is only known once it has been evaluated.
func TestResolvedDefaultIdentityClearsTheGlobalDefault(t *testing.T) {
	tests := []struct {
		name      string
		resolved  any
		wantDev   any
		wantAdmin any
	}{
		{"resolves to true", true, true, false},
		{"resolves to false", false, false, true},
		{"resolves to a string", "true", "true", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			atmosConfig := templatingEnabledConfig()
			atmosConfig.Auth = provenanceAtmosConfig("", "").Auth
			layer := map[string]any{"identities": map[string]any{"dev": map[string]any{"default": "!template 'resolved before stage three'"}}}
			stored, ctx, err := processAuthConfig(atmosConfig, globalAuthAsMap(t, atmosConfig), []map[string]any{layer})
			require.NoError(t, err)
			// The whole-document pass has evaluated the function by the time deferred values are resolved.
			identities := stored["identities"].(map[string]any)
			identities["dev"].(map[string]any)["default"] = tc.resolved

			info := &schema.ConfigAndStacksInfo{
				ComponentSection:      map[string]any{cfg.AuthSectionName: stored},
				DeferredMergeContexts: ComponentDeferredContexts{cfg.AuthSectionName: ctx},
			}
			require.NoError(t, resolveDeferredYamlFunctions(atmosConfig, info, &schema.Settings{}, map[string]any{}, nil, nil))

			assert.Equal(t, tc.wantDev, identities["dev"].(map[string]any)["default"])
			assert.Equal(t, tc.wantAdmin, identities["admin"].(map[string]any)["default"])
		})
	}
}

// TestResolvedDefaultIdentityKeepsAStackDeclaredGlobalDefault verifies that only a default inherited from
// atmos.yaml is cleared: a component that itself marks the identity of atmos.yaml as a default keeps that
// marker, so two defaults declared at the same level stay visible as a conflict instead of being hidden.
func TestResolvedDefaultIdentityKeepsAStackDeclaredGlobalDefault(t *testing.T) {
	tests := []struct {
		name      string
		layer     map[string]any
		resolved  any
		wantAdmin any
	}{
		{
			name: "both marked statically",
			layer: map[string]any{"identities": map[string]any{
				"admin": map[string]any{"default": true},
				"dev":   map[string]any{"default": true},
			}},
			resolved:  true,
			wantAdmin: true,
		},
		{
			name: "global default re-declared, other resolves to true",
			layer: map[string]any{"identities": map[string]any{
				"admin": map[string]any{"default": true},
				"dev":   map[string]any{"default": "!template 'resolved before stage three'"},
			}},
			resolved:  true,
			wantAdmin: true,
		},
		{
			name: "inherited global default is superseded",
			layer: map[string]any{"identities": map[string]any{
				"dev": map[string]any{"default": "!template 'resolved before stage three'"},
			}},
			resolved:  true,
			wantAdmin: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			atmosConfig := templatingEnabledConfig()
			atmosConfig.Auth = provenanceAtmosConfig("", "").Auth
			stored, ctx, err := processAuthConfig(atmosConfig, globalAuthAsMap(t, atmosConfig), []map[string]any{tc.layer})
			require.NoError(t, err)
			identities := stored["identities"].(map[string]any)
			if _, isFunction := identities["dev"].(map[string]any)["default"].(string); isFunction {
				identities["dev"].(map[string]any)["default"] = tc.resolved
			}

			info := &schema.ConfigAndStacksInfo{
				ComponentSection:      map[string]any{cfg.AuthSectionName: stored},
				DeferredMergeContexts: ComponentDeferredContexts{cfg.AuthSectionName: ctx},
			}
			require.NoError(t, resolveDeferredYamlFunctions(atmosConfig, info, &schema.Settings{}, map[string]any{}, nil, nil))

			assert.Equal(t, true, identities["dev"].(map[string]any)["default"])
			assert.Equal(t, tc.wantAdmin, identities["admin"].(map[string]any)["default"])
		})
	}

	t.Run("no auth contribution is a no-op", func(t *testing.T) {
		section := map[string]any{cfg.AuthSectionName: map[string]any{"identities": map[string]any{
			"admin": map[string]any{"default": true}, "dev": map[string]any{"default": true},
		}}}
		clearInheritedDefaultsSupersededByStack(nil, section)
		clearInheritedDefaultsSupersededByStack(m.NewDeferredMergeContext(), section)
		identities := section[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
		assert.Equal(t, true, identities["admin"].(map[string]any)["default"])
	})
}
