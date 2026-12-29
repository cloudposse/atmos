package aws

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

var (
	_ = schema.Identity{Credentials: map[string]any{}, Env: []schema.EnvironmentVariable{}}
	_ = schema.EnvironmentVariable{Key: "", Value: ""}
)

func TestAWSIdentityDelivery(t *testing.T) {
	for kind, newIdentity := range map[string]func(string, *schema.Identity) (types.Identity, error){
		"aws/user": NewUserIdentity, "aws/permission-set": NewPermissionSetIdentity, "aws/assume-role": NewAssumeRoleIdentity, "aws/assume-root": NewAssumeRootIdentity,
	} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "ATMOS_XDG_CONFIG_HOME"} {
				t.Setenv(key, home)
			}
			config := &schema.Identity{Kind: kind, Via: &schema.IdentityVia{Provider: "provider"}, Credentials: map[string]any{"delivery": "wrong"}}
			identity, err := newIdentity("target", config)
			require.NoError(t, err)
			require.ErrorIs(t, identity.Validate(), errUtils.ErrInvalidCredentialDelivery)
			config.Credentials["delivery"] = "env"
			_, err = identity.Environment()
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			_, err = identity.PrepareEnvironment(t.Context(), map[string]string{"AWS_PROFILE": "inherited"})
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			session := &types.AWSCredentials{AccessKeyID: "synthetic-target", SecretAccessKey: "synthetic-secret", SessionToken: "synthetic-session", Region: "us-east-2"}
			p := &types.PostAuthenticateParams{IdentityName: "target", ProviderName: "provider", Credentials: session, AuthContext: &schema.AuthContext{}, StackInfo: &schema.ConfigAndStacksInfo{}}
			require.NoError(t, identity.PostAuthenticate(t.Context(), p))
			assert.Equal(t, &schema.AWSAuthContext{Profile: "target", Region: session.Region, EnvDelivery: true}, p.AuthContext.AWS)
			data, err := json.Marshal(p.AuthContext)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "synthetic")
			env, err := identity.Environment()
			require.NoError(t, err)
			assert.Equal(t, session.AccessKeyID, env["AWS_ACCESS_KEY_ID"])
			assert.Equal(t, session.SecretAccessKey, env["AWS_SECRET_ACCESS_KEY"])
			assert.Equal(t, session.SessionToken, env["AWS_SESSION_TOKEN"])
			child, err := identity.PrepareEnvironment(t.Context(), map[string]string{"AWS_PROFILE": "inherited"})
			require.NoError(t, err)
			assert.Equal(t, env, child)
			require.NoError(t, filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					assert.NotContains(t, []string{"credentials", "config"}, entry.Name(), path)
				}
				return err
			}))
			config.Credentials["delivery"] = "profile"
			profile, err := newIdentity("target", config)
			require.NoError(t, err)
			require.NoError(t, profile.PostAuthenticate(t.Context(), p))
			assert.FileExists(t, p.AuthContext.AWS.CredentialsFile)
			assert.FileExists(t, p.AuthContext.AWS.ConfigFile)
			assert.Equal(t, "target", p.StackInfo.ComponentEnvSection["AWS_PROFILE"])
			assert.NotContains(t, p.StackInfo.ComponentEnvSection, "AWS_ACCESS_KEY_ID")
		})
	}
}

// TestDeliversSessionInEnvironment verifies that each AWS identity reports its configured delivery
// through the shared capability, so the auth manager needs no AWS-specific checks.
func TestDeliversSessionInEnvironment(t *testing.T) {
	for kind, newIdentity := range map[string]func(string, *schema.Identity) (types.Identity, error){
		"aws/user": NewUserIdentity, "aws/permission-set": NewPermissionSetIdentity, "aws/assume-role": NewAssumeRoleIdentity, "aws/assume-root": NewAssumeRootIdentity,
	} {
		for delivery, want := range map[string]bool{"": false, "profile": false, "env": true, "wrong": false} {
			t.Run(kind+"/"+delivery, func(t *testing.T) {
				config := &schema.Identity{Kind: kind, Via: &schema.IdentityVia{Provider: "provider"}, Credentials: map[string]any{}}
				if delivery != "" {
					config.Credentials["delivery"] = delivery
				}
				identity, err := newIdentity("target", config)
				require.NoError(t, err)
				deliverer, ok := identity.(types.SessionEnvironmentDeliverer)
				require.True(t, ok, "AWS identities implement the delivery capability")
				assert.Equal(t, want, deliverer.DeliversSessionInEnvironment())
			})
		}
	}
}

// TestEnvDeliveryIdentityEnvironment verifies that env-mode Environment() applies identity env settings
// like profile mode, keeps the session authoritative, and leaves PrepareEnvironment unchanged.
func TestEnvDeliveryIdentityEnvironment(t *testing.T) {
	for kind, newIdentity := range map[string]func(string, *schema.Identity) (types.Identity, error){
		"aws/user": NewUserIdentity, "aws/permission-set": NewPermissionSetIdentity, "aws/assume-role": NewAssumeRoleIdentity, "aws/assume-root": NewAssumeRootIdentity,
	} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "ATMOS_XDG_CONFIG_HOME"} {
				t.Setenv(key, home)
			}
			config := &schema.Identity{
				Kind: kind, Via: &schema.IdentityVia{Provider: "provider"},
				Credentials: map[string]any{"delivery": "env"},
				Env: []schema.EnvironmentVariable{
					{Key: "CUSTOM_SETTING", Value: "from-identity"},
					{Key: "AWS_REGION", Value: "eu-central-1"},
					{Key: "AWS_ACCESS_KEY_ID", Value: "identity-override"},
					{Key: "AWS_SECRET_ACCESS_KEY", Value: "identity-override"},
					{Key: "AWS_SESSION_TOKEN", Value: "identity-override"},
					{Key: "AWS_SECURITY_TOKEN", Value: "identity-override"},
					{Key: "AWS_PROFILE", Value: "identity-profile"},
					{Key: "aws_shared_credentials_file", Value: "identity-file"},
				},
			}
			identity, err := newIdentity("target", config)
			require.NoError(t, err)
			session := &types.AWSCredentials{AccessKeyID: "synthetic-target", SecretAccessKey: "synthetic-secret", SessionToken: "synthetic-session", Region: "us-east-2"}
			p := &types.PostAuthenticateParams{IdentityName: "target", ProviderName: "provider", Credentials: session, AuthContext: &schema.AuthContext{}, StackInfo: &schema.ConfigAndStacksInfo{}}
			require.NoError(t, identity.PostAuthenticate(t.Context(), p))

			env, err := identity.Environment()
			require.NoError(t, err)
			assert.Equal(t, "from-identity", env["CUSTOM_SETTING"])
			assert.Equal(t, "eu-central-1", env["AWS_REGION"])
			assert.Equal(t, session.AccessKeyID, env["AWS_ACCESS_KEY_ID"])
			assert.Equal(t, session.SecretAccessKey, env["AWS_SECRET_ACCESS_KEY"])
			assert.Equal(t, session.SessionToken, env["AWS_SESSION_TOKEN"])
			assert.Equal(t, session.SessionToken, env["AWS_SECURITY_TOKEN"])
			for _, key := range []string{"AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "aws_shared_credentials_file", "AWS_CONFIG_FILE"} {
				assert.NotContains(t, env, key)
			}

			// PrepareEnvironment never applies identity env settings, in either mode.
			child, err := identity.PrepareEnvironment(t.Context(), map[string]string{"OTHER": "inherited"})
			require.NoError(t, err)
			assert.NotContains(t, child, "CUSTOM_SETTING")
			assert.Equal(t, "inherited", child["OTHER"])
			assert.Equal(t, session.AccessKeyID, child["AWS_ACCESS_KEY_ID"])
			assert.Equal(t, session.SessionToken, child["AWS_SESSION_TOKEN"])
			assert.NotContains(t, child, "AWS_PROFILE")
		})
	}
}

// TestEnvDeliveryLogoutAndCredentialsExist verifies that CredentialsExist reports the env-mode session
// and that Logout discards it even when profile-file cleanup fails.
func TestEnvDeliveryLogoutAndCredentialsExist(t *testing.T) {
	for kind, newIdentity := range map[string]func(string, *schema.Identity) (types.Identity, error){
		"aws/user": NewUserIdentity, "aws/permission-set": NewPermissionSetIdentity, "aws/assume-role": NewAssumeRoleIdentity, "aws/assume-root": NewAssumeRootIdentity,
	} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "ATMOS_XDG_CONFIG_HOME"} {
				t.Setenv(key, home)
			}
			config := &schema.Identity{Kind: kind, Via: &schema.IdentityVia{Provider: "provider"}, Credentials: map[string]any{"delivery": "env"}}
			identity, err := newIdentity("target", config)
			require.NoError(t, err)

			exists, err := identity.CredentialsExist()
			require.NoError(t, err)
			assert.False(t, exists, "no session before authentication")

			session := &types.AWSCredentials{AccessKeyID: "synthetic-target", SecretAccessKey: "synthetic-secret", SessionToken: "synthetic-session"}
			p := &types.PostAuthenticateParams{IdentityName: "target", ProviderName: "provider", Credentials: session, AuthContext: &schema.AuthContext{}, StackInfo: &schema.ConfigAndStacksInfo{}}
			require.NoError(t, identity.PostAuthenticate(t.Context(), p))
			exists, err = identity.CredentialsExist()
			require.NoError(t, err)
			assert.True(t, exists, "env-mode session counts as existing credentials")

			// The result is ignored on purpose: the session must be cleared whether or not file cleanup succeeds.
			_ = identity.Logout(t.Context())

			exists, err = identity.CredentialsExist()
			require.NoError(t, err)
			assert.False(t, exists)
			_, err = identity.Environment()
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			_, err = identity.PrepareEnvironment(t.Context(), map[string]string{})
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			_, err = identity.LoadCredentials(t.Context())
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
		})
	}
}
