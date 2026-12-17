package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
)

type freshTestProvider struct {
	ambientTestProvider
	fresh bool
}

func (p *freshTestProvider) RequiresFreshAuthentication() bool { return p.fresh }

// TestFreshAuthenticationCachePolicy checks both passive and process caches with a
// future provider kind; ordinary ambient providers retain process-cache reuse.
func TestFreshAuthenticationCachePolicy(t *testing.T) {
	for _, requiresFresh := range []bool{false, true} {
		name := "ordinary ambient provider"
		if requiresFresh {
			name = "fresh-authentication provider"
		}
		t.Run(name, func(t *testing.T) {
			resetProcessCredentialCache()
			t.Cleanup(resetProcessCredentialCache)
			old := &types.GCPCredentials{AccessToken: "previous-job", TokenExpiry: time.Now().Add(time.Hour)}
			fresh := &types.GCPCredentials{AccessToken: "current-job", TokenExpiry: time.Now().Add(time.Hour)}
			provider := &freshTestProvider{fresh: requiresFresh, ambientTestProvider: ambientTestProvider{
				testProvider: testProvider{name: "source", kind: "future/oidc"}, ambient: true, resolved: fresh,
			}}
			identity := &passthroughIdentity{countingIdentity: countingIdentity{provider: "source"}}
			store := &testStore{data: map[string]any{"source": old, "target": old}}
			m := newAmbientChainManager("source", "target", provider, identity, store)
			cached, err := m.GetCachedCredentials(t.Context(), "target")
			if requiresFresh {
				require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
				assert.Nil(t, cached)
			} else {
				require.NoError(t, err)
				assert.Same(t, old, cached.Credentials)
			}
			key := m.chainCacheKey()
			require.NotEmpty(t, key)
			processCredentialCache.Store(key, &processCachedCreds{credentials: old})
			for range 2 {
				got, err := m.authenticateChain(context.Background(), "target")
				require.NoError(t, err)
				if requiresFresh {
					assert.Same(t, fresh, got)
				} else {
					assert.Same(t, old, got)
				}
			}
			if requiresFresh {
				assert.EqualValues(t, 2, provider.callCount.Load())
				assert.Empty(t, store.data, "fresh credentials must not be persisted in the keyring")
			} else {
				assert.Zero(t, provider.callCount.Load(), "ordinary ambient providers keep their process cache")
			}
		})
	}
}

// TestFreshEnvironmentRequiresCurrentAuthentication also checks that a failed
// refresh cannot leave an earlier successful authentication eligible for export.
func TestFreshEnvironmentRequiresCurrentAuthentication(t *testing.T) {
	t.Setenv("ATMOS_XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	t.Setenv("ATMOS_AUTH_REALM", "")
	t.Setenv(AuthExecCredentialFilesBasePathEnv, "")
	t.Setenv("ATMOS_OIDC_TOKEN", "synthetic-job-token")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := fmt.Fprint(w, gitlabSTSResponse("AssumeRoleWithWebIdentity", "runner-key", time.Now().Add(time.Hour)))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	config := gitlabChainConfig(server.URL)
	config.Keyring.Type = types.CredentialStoreTypeMemory
	m, err := NewDefaultManagerWithOptions(config, "", WithCredentialFilesBasePath(t.TempDir()))
	require.NoError(t, err)
	_, err = m.GetEnvironmentVariables("runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	_, err = m.PrepareShellEnvironment(t.Context(), "runner", nil)
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	_, err = m.Authenticate(t.Context(), "runner")
	require.NoError(t, err)
	_, err = m.GetEnvironmentVariables("runner")
	require.NoError(t, err)
	require.NoError(t, m.Logout(t.Context(), "runner", false))
	_, err = m.GetEnvironmentVariables("runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	_, err = m.Authenticate(t.Context(), "runner")
	require.NoError(t, err)
	t.Setenv("ATMOS_OIDC_TOKEN", "")
	_, err = m.Authenticate(t.Context(), "runner")
	require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	_, err = m.GetEnvironmentVariables("runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	_, err = m.PrepareShellEnvironment(t.Context(), "runner", nil)
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
}
