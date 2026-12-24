package onepassword_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/plugin/adapter/onepassword"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store/authbridge"
)

func TestDesktopIdentities(t *testing.T) {
	t.Setenv("OP_ACCOUNT", "default")
	var scopes []string
	session := &onepassword.Session{
		DisplayName: func(account string) string { return account + ".test" },
		Login: func(_ context.Context, scope, account string) (string, error) {
			scopes = append(scopes, scope)
			return account, nil
		},
		Forget: func(_ context.Context, scope string) error { scopes = append(scopes, "forget "+scope); return nil },
	}
	cleanup, err := session.Register()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	cfg := &schema.AuthConfig{Providers: map[string]schema.Provider{"desktop": {Kind: onepassword.ProviderKind}}, Identities: map[string]schema.Identity{
		"work":     {Kind: onepassword.IdentityKind, Via: &schema.IdentityVia{Provider: "desktop"}, Spec: map[string]any{"account": "work-id"}},
		"personal": {Kind: onepassword.IdentityKind, Via: &schema.IdentityVia{Provider: "desktop"}},
	}}
	cfg.Keyring.Type = "memory"
	manager, err := auth.NewDefaultManager(cfg, t.TempDir())
	require.NoError(t, err)
	resolver := authbridge.NewResolver(manager, nil)
	for _, tc := range []struct{ name, account string }{{"work", "work-id"}, {"personal", "default"}} {
		got, err := resolver.ResolveOnePasswordAccount(t.Context(), tc.name)
		require.NoError(t, err)
		require.Equal(t, tc.account, got)
		info, err := manager.Authenticate(t.Context(), tc.name)
		require.NoError(t, err)
		require.Equal(t, tc.account+".test", info.Account)
		require.Equal(t, tc.account, info.Principal)
	}
	require.NoError(t, manager.Logout(t.Context(), "personal", false))
	require.Equal(t, []string{"onepassword/account/work", "onepassword/account/personal", "forget onepassword/account/personal"}, scopes)
}
