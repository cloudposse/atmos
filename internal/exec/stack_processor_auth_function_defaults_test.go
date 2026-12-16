package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// legacyFunctionStringsEdition is an edition pinned before YAML functions required explicit tags, so a string
// that starts with a function name is evaluated.
const legacyFunctionStringsEdition = "2026-01-01"

// resolveComponentAuth merges a stack layer over the global auth of provenanceAtmosConfig, resolves every
// function in it, and returns the resulting identities.
func resolveComponentAuth(t *testing.T, edition string, layer map[string]any) map[string]any {
	t.Helper()
	atmosConfig := templatingEnabledConfig()
	atmosConfig.Auth = provenanceAtmosConfig("", "").Auth
	atmosConfig.Edition = edition
	stored, ctx, err := processAuthConfig(atmosConfig, globalAuthAsMap(t, atmosConfig), []map[string]any{layer})
	require.NoError(t, err)

	info := &schema.ConfigAndStacksInfo{
		ComponentSection:      map[string]any{cfg.AuthSectionName: stored},
		DeferredMergeContexts: ComponentDeferredContexts{cfg.AuthSectionName: ctx},
	}
	require.NoError(t, resolveDeferredYamlFunctions(atmosConfig, info, &schema.Settings{}, map[string]any{}, nil, nil))
	identities, ok := info.ComponentSection[cfg.AuthSectionName].(map[string]any)["identities"].(map[string]any)
	require.True(t, ok)
	return identities
}

// identityDefault returns the `default` of an identity, or nil when the identity is not a map.
func identityDefault(identities map[string]any, name string) any {
	entry, _ := identities[name].(map[string]any)
	return entry["default"]
}

// TestFunctionValuedIdentityDefaultProvenance verifies that a default produced by a function that replaces a
// whole identity, or the whole `identities` map, counts as declared by the stack layer: two defaults that the
// same layer declares stay visible as a conflict, while a default that only atmos.yaml declares is still
// cleared when the stack chooses another default.
func TestFunctionValuedIdentityDefaultProvenance(t *testing.T) {
	tests := []struct {
		name      string
		admin     string
		wantAdmin any
	}{
		{name: "a whole-identity function that declares the default", admin: `!template {"default":true}`, wantAdmin: true},
		{name: "a whole-identity function that declares no default", admin: `!template {"tags":["stack"]}`, wantAdmin: false},
		{name: "a whole-identity function that declares the default false", admin: `!template {"default":false}`, wantAdmin: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			identities := resolveComponentAuth(t, legacyFunctionStringsEdition, map[string]any{"identities": map[string]any{
				"admin": tc.admin,
				"dev":   map[string]any{"default": "!template true"},
			}})
			assert.Equal(t, true, identityDefault(identities, "dev"))
			assert.Equal(t, tc.wantAdmin, identityDefault(identities, "admin"))
			assert.Equal(t, "aws/permission-set", identities["admin"].(map[string]any)["kind"], "the global fields of the identity remain")
		})
	}

	replaced := []struct {
		name       string
		identities string
		wantAdmin  any
	}{
		{name: "an identities function that declares both defaults", identities: `!template {"admin":{"default":true},"dev":{"default":true}}`, wantAdmin: true},
		{name: "an identities function that declares only the new default", identities: `!template {"dev":{"default":true}}`, wantAdmin: false},
	}
	for _, tc := range replaced {
		t.Run(tc.name, func(t *testing.T) {
			identities := resolveComponentAuth(t, legacyFunctionStringsEdition, map[string]any{"identities": tc.identities})
			assert.Equal(t, true, identityDefault(identities, "dev"))
			assert.Equal(t, tc.wantAdmin, identityDefault(identities, "admin"))
		})
	}

	t.Run("an explicit tag that declares the default", func(t *testing.T) {
		identities := resolveComponentAuth(t, "", map[string]any{"identities": map[string]any{
			"admin": yamlsource.Source{Tag: "!template", Argument: `{"default":true}`}.Encode(),
			"dev":   map[string]any{"default": yamlsource.Source{Tag: "!template", Argument: "true"}.Encode()},
		}})
		assert.Equal(t, true, identityDefault(identities, "dev"))
		assert.Equal(t, true, identityDefault(identities, "admin"))
	})
}
