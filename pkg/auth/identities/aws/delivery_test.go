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

var _ = schema.Identity{Credentials: map[string]any{}}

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
