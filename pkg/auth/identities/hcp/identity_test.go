package hcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// A compile-time guard: a rename of these fields fails the build here.
var _ = schema.Identity{Kind: types.IdentityKindHCPServicePrincipal, Spec: map[string]any{}}

func newIdentity(t *testing.T, spec map[string]any) (*Identity, error) {
	t.Helper()
	identity, err := NewIdentity("hcp", &schema.Identity{Kind: types.IdentityKindHCPServicePrincipal, Spec: spec})
	if err != nil {
		return nil, err
	}
	return identity.(*Identity), nil
}

func tokenServer(t *testing.T, status int, body string, seen *map[string]string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		if seen != nil {
			*seen = map[string]string{"grant": r.Form.Get("grant_type"), "id": r.Form.Get("client_id"), "secret": r.Form.Get("client_secret"), "audience": r.Form.Get("audience")}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestNewIdentity_Validation(t *testing.T) {
	tests := []struct {
		name string
		spec map[string]any
	}{
		{"missing secret variable", map[string]any{"client_id": "abc"}},
		{"both client id forms", map[string]any{"client_id": "abc", "client_id_env": "ID", "client_secret_env": "SECRET"}},
		{"neither client id form", map[string]any{"client_secret_env": "SECRET"}},
		{"bad variable name", map[string]any{"client_id": "abc", "client_secret_env": "not valid"}},
		{"unknown field", map[string]any{"client_id": "abc", "client_secret_env": "SECRET", "extra": "x"}},
		{"non string field", map[string]any{"client_id": 1, "client_secret_env": "SECRET"}},
		{"relative token url", map[string]any{"client_id": "abc", "client_secret_env": "SECRET", "token_url": "/oauth"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newIdentity(t, tt.spec)
			require.ErrorIs(t, err, errUtils.ErrInvalidIdentityConfig)
		})
	}
	t.Run("valid", func(t *testing.T) {
		identity, err := newIdentity(t, map[string]any{"client_id": "abc", "client_secret_env": "SECRET"})
		require.NoError(t, err)
		assert.Equal(t, types.IdentityKindHCPServicePrincipal, identity.Kind())
		assert.True(t, identity.IsStandalone())
	})
	t.Run("a via chain is refused", func(t *testing.T) {
		_, err := NewIdentity("hcp", &schema.Identity{Kind: types.IdentityKindHCPServicePrincipal, Via: &schema.IdentityVia{Provider: "p"}})
		require.ErrorIs(t, err, errUtils.ErrInvalidIdentityConfig)
	})
}

func TestStandaloneKind(t *testing.T) {
	assert.True(t, types.IsStandaloneIdentityKind(types.IdentityKindHCPServicePrincipal))
}

func TestAuthenticate_ExchangesClientCredentials(t *testing.T) {
	t.Setenv("HCP_TEST_SECRET", "s3cr3t-value-unique-1")
	var seen map[string]string
	url := tokenServer(t, http.StatusOK, `{"access_token":"tok-abc","expires_in":3600}`, &seen)
	identity, err := newIdentity(t, map[string]any{"client_id": "client-1", "client_secret_env": "HCP_TEST_SECRET", "token_url": url})
	require.NoError(t, err)

	creds, err := identity.Authenticate(context.Background(), nil)

	require.NoError(t, err)
	hcpCreds, ok := creds.(*types.HCPCredentials)
	require.True(t, ok)
	assert.Equal(t, "tok-abc", hcpCreds.AccessToken)
	assert.False(t, hcpCreds.IsExpired())
	assert.Equal(t, map[string]string{"grant": "client_credentials", "id": "client-1", "secret": "s3cr3t-value-unique-1", "audience": Audience}, seen)
	assert.NotContains(t, hcpCreds.String(), "tok-abc", "the token is never printed")
}

func TestAuthenticate_Failures(t *testing.T) {
	t.Run("missing secret", func(t *testing.T) {
		t.Setenv("HCP_TEST_SECRET", "")
		identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "HCP_TEST_SECRET"})
		require.NoError(t, err)
		_, err = identity.Authenticate(context.Background(), nil)
		require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	})
	t.Run("endpoint refuses", func(t *testing.T) {
		t.Setenv("HCP_TEST_SECRET", "x-secret")
		identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "HCP_TEST_SECRET", "token_url": tokenServer(t, http.StatusUnauthorized, `{}`, nil)})
		require.NoError(t, err)
		_, err = identity.Authenticate(context.Background(), nil)
		require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
		assert.NotContains(t, err.Error(), "x-secret")
	})
	t.Run("no token in the answer", func(t *testing.T) {
		t.Setenv("HCP_TEST_SECRET", "x-secret")
		identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "HCP_TEST_SECRET", "token_url": tokenServer(t, http.StatusOK, `{}`, nil)})
		require.NoError(t, err)
		_, err = identity.Authenticate(context.Background(), nil)
		require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	})
	t.Run("cancelled context", func(t *testing.T) {
		t.Setenv("HCP_TEST_SECRET", "x-secret")
		identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "HCP_TEST_SECRET", "token_url": tokenServer(t, http.StatusOK, `{}`, nil)})
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = identity.Authenticate(ctx, nil)
		require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	})
}

func TestPrepareEnvironment(t *testing.T) {
	t.Setenv("HCP_TEST_SECRET", "s3cr3t-value-unique-2")
	t.Setenv("HCP_TEST_ID", "client-2")
	identity, err := newIdentity(t, map[string]any{"client_id_env": "HCP_TEST_ID", "client_secret_env": "HCP_TEST_SECRET", "organization_id": "org-1", "project_id": "proj-1"})
	require.NoError(t, err)

	env, err := identity.PrepareEnvironment(context.Background(), map[string]string{"KEEP": "yes"})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"KEEP": "yes", "HCP_CLIENT_ID": "client-2", "HCP_CLIENT_SECRET": "s3cr3t-value-unique-2",
		"HCP_ORGANIZATION_ID": "org-1", "HCP_PROJECT_ID": "proj-1",
	}, env)
}

func TestPrepareEnvironment_MissingSecretFails(t *testing.T) {
	t.Setenv("HCP_TEST_SECRET", "")
	identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "HCP_TEST_SECRET"})
	require.NoError(t, err)

	_, err = identity.PrepareEnvironment(context.Background(), nil)

	require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
}

func TestLifecycleHasNoFiles(t *testing.T) {
	identity, err := newIdentity(t, map[string]any{"client_id": "c", "client_secret_env": "S"})
	require.NoError(t, err)
	env, _ := identity.Environment()
	paths, _ := identity.Paths()
	exists, _ := identity.CredentialsExist()
	loaded, _ := identity.LoadCredentials(context.Background())
	assert.Empty(t, env)
	assert.Empty(t, paths)
	assert.False(t, exists)
	assert.Nil(t, loaded)
	require.NoError(t, identity.Logout(context.Background()))
	require.NoError(t, identity.PostAuthenticate(context.Background(), nil))
}
