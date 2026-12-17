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
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestManagerCredentialFileScope covers inherited and explicit scopes for fresh
// providers while preserving shared storage for providers that own durable sessions.
func TestManagerCredentialFileScope(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     string
		explicit bool
		clear    bool
		shared   bool
	}{
		{name: "inherited GitLab scope", kind: types.ProviderKindGitLabOIDC},
		{name: "explicit scope overrides inherited scope", kind: types.ProviderKindGitLabOIDC, explicit: true},
		{name: "explicit empty scope clears inherited scope", kind: types.ProviderKindGitLabOIDC, explicit: true, clear: true},
		{name: "GitHub OIDC retains shared storage", kind: "github/oidc", shared: true},
		{name: "non-ambient provider retains shared storage", kind: "mock", explicit: true, shared: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ATMOS_XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("ATMOS_AUTH_REALM", "")
			t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
			inherited := t.TempDir()
			t.Setenv(AuthExecCredentialFilesBasePathEnv, inherited)
			basePath := inherited
			var options []ManagerOption
			if tc.explicit {
				basePath = t.TempDir()
				if tc.clear {
					basePath = ""
				}
				options = []ManagerOption{WithCredentialFilesBasePath(basePath)}
			}
			config := gitlabChainConfig("")
			provider := config.Providers["gitlab"]
			provider.Kind = tc.kind
			config.Providers["gitlab"] = provider
			store := types.NewMockCredentialStore(gomock.NewController(t))
			creds := &types.AWSCredentials{
				AccessKeyID: "current-job-key", SecretAccessKey: "synthetic-secret", SessionToken: "current-session",
				Region: "eu-west-1", Expiration: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			}
			if tc.shared {
				basePath = ""
				store.EXPECT().Retrieve("runner", config.Realm).Return(creds, nil)
			}
			require.NoError(t, awsCloud.SetupFiles("gitlab", "runner", creds, basePath, config.Realm))
			m, err := NewAuthManager(config, store, validation.NewValidator(), nil, "")
			require.NoError(t, err)
			m = applyManagerOptions(m, options...)

			info, err := m.GetCachedCredentials(context.Background(), "runner")

			if tc.kind == types.ProviderKindGitLabOIDC {
				require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			} else {
				require.NoError(t, err)
				assert.Equal(t, "current-job-key", info.Credentials.(*types.AWSCredentials).AccessKeyID)
			}
			environment, err := m.(*manager).identities["runner"].Environment()
			require.NoError(t, err)
			files, err := awsCloud.NewAWSFileManager(basePath, config.Realm)
			require.NoError(t, err)
			assert.Equal(t, files.GetCredentialsPath("gitlab"), environment["AWS_SHARED_CREDENTIALS_FILE"])
		})
	}
}

// scopedTestIdentity represents a future cloud identity with its own file layout.
type scopedTestIdentity struct {
	types.Identity
	basePath string
}

func (i *scopedTestIdentity) SetCredentialFilesBasePath(basePath string) {
	i.basePath = basePath
}

// TestCredentialFileScopeUsesCapabilities ensures neither the cloud nor provider
// kind decides whether an identity receives invocation-owned storage.
func TestCredentialFileScopeUsesCapabilities(t *testing.T) {
	for _, kind := range []string{"gcp/service-account", "azure/subscription"} {
		t.Run(kind, func(t *testing.T) {
			provider := &freshTestProvider{fresh: true, ambientTestProvider: ambientTestProvider{
				testProvider: testProvider{name: "source", kind: "future/oidc"}, ambient: true,
			}}
			identity := &scopedTestIdentity{}
			plain := types.NewMockIdentity(gomock.NewController(t))
			m := &manager{
				credentialFilesBasePath: t.TempDir(),
				config: &schema.AuthConfig{Identities: map[string]schema.Identity{
					"target": {Kind: kind, Via: &schema.IdentityVia{Identity: "parent"}},
					"parent": {Kind: kind, Via: &schema.IdentityVia{Provider: "source"}},
				}},
				providers:  map[string]types.Provider{"source": provider},
				identities: map[string]types.Identity{"target": identity, "parent": plain},
			}

			m.configureScopedCredentialFiles()

			assert.Equal(t, m.credentialFilesBasePath, identity.basePath)
			assert.True(t, m.usesScopedCredentialFiles("target"))
			assert.False(t, m.usesScopedCredentialFiles("parent"), "an identity must opt into file scoping")

			provider.ambient = false
			m.configureScopedCredentialFiles()
			assert.Empty(t, identity.basePath, "non-ambient providers retain their configured storage")
			assert.False(t, m.usesScopedCredentialFiles("target"))
		})
	}
}

func TestGitLabIsolatedAuthenticationKeepsFileScope(t *testing.T) {
	resetProcessCredentialCache()
	t.Cleanup(resetProcessCredentialCache)
	t.Setenv("ATMOS_XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	t.Setenv("ATMOS_AUTH_REALM", "")
	t.Setenv(AuthExecCredentialFilesBasePathEnv, "")
	t.Setenv("ATMOS_OIDC_TOKEN", "synthetic-token")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, gitlabSTSResponse("AssumeRoleWithWebIdentity", "runner-key", time.Now().Add(time.Hour)))
	}))
	t.Cleanup(server.Close)
	config := gitlabChainConfig(server.URL)
	config.Keyring.Type = types.CredentialStoreTypeMemory
	basePath := t.TempDir()
	m, err := NewDefaultManagerWithOptions(config, "", WithCredentialFilesBasePath(basePath))
	require.NoError(t, err)

	result, err := m.AuthenticateIsolated(context.Background(), "runner")

	require.NoError(t, err)
	files, err := awsCloud.NewAWSFileManager(basePath, config.Realm)
	require.NoError(t, err)
	assert.Equal(t, files.GetCredentialsPath("gitlab"), result.AWS.CredentialsFile)
	assert.FileExists(t, result.AWS.CredentialsFile)
	shared, err := awsCloud.NewAWSFileManager("", config.Realm)
	require.NoError(t, err)
	assert.NoFileExists(t, shared.GetCredentialsPath("gitlab"))
}
