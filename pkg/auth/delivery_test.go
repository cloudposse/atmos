package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/registry"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestManagedSessionVariables(t *testing.T) {
	for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN"} {
		assert.True(t, isAuthManagedVar(key), key)
	}
	assert.False(t, isAuthManagedVar("UNRELATED"))
}

func TestUnsupportedCredentialDelivery(t *testing.T) {
	for _, kind := range []string{"aws/ambient", "ambient", "aws/credential-process", "aws/emulator"} {
		t.Run(kind, func(t *testing.T) {
			identity, err := registry.NewIdentity("target", &schema.Identity{Kind: kind, Credentials: map[string]any{"delivery": "profile"}})
			require.NoError(t, err)
			require.ErrorIs(t, identity.Validate(), errUtils.ErrInvalidCredentialDelivery)

			// An empty value means unset, so it is not reported as an unsupported setting.
			empty, err := registry.NewIdentity("target", &schema.Identity{Kind: kind, Credentials: map[string]any{"delivery": nil}})
			require.NoError(t, err)
			assert.NotErrorIs(t, empty.Validate(), errUtils.ErrInvalidCredentialDelivery)
		})
	}
}

func TestDiagnosticEnvironment(t *testing.T) {
	section := map[string]any{"AWS_ACCESS_KEY_ID": "synthetic-key", "AWS_SECRET_ACCESS_KEY": "synthetic-secret", "AWS_SESSION_TOKEN": "synthetic-token", "AWS_SECURITY_TOKEN": "synthetic-token", "AWS_REGION": "eu-west-1"}
	assert.Equal(t, map[string]any{"AWS_REGION": "eu-west-1"}, diagnosticEnvironment(section))
	assert.Equal(t, "synthetic-key", section["AWS_ACCESS_KEY_ID"])
}

// A passive lookup must never return the IAM keys used to mint a session.
func TestCachedDeliveryRequiresInvocationSession(t *testing.T) {
	config := schema.Identity{Kind: "aws/user", Credentials: map[string]any{"delivery": "env"}}
	identity, err := registry.NewIdentity("target", &config)
	require.NoError(t, err)
	base := &types.AWSCredentials{AccessKeyID: "synthetic-base", SecretAccessKey: "synthetic-base-secret"}
	m := &manager{config: &schema.AuthConfig{Identities: map[string]schema.Identity{"target": config}}, identities: map[string]types.Identity{"target": identity}, credentialStore: &testStore{data: map[string]any{"target": base}}}
	_, err = m.GetCachedCredentials(t.Context(), "target")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	_, err = m.PrepareShellEnvironment(t.Context(), "target", []string{"AWS_PROFILE=ambient"})
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
	session := &types.AWSCredentials{AccessKeyID: "synthetic-session", SecretAccessKey: "synthetic-secret", SessionToken: "synthetic-token"}
	require.NoError(t, identity.PostAuthenticate(t.Context(), &types.PostAuthenticateParams{IdentityName: "target", Credentials: session}))
	cached, err := m.GetCachedCredentials(t.Context(), "target")
	require.NoError(t, err)
	assert.Equal(t, session, cached.Credentials)
	assert.Empty(t, cached.Environment)
}
