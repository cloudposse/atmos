package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the configuration fields these tests rely on.
var (
	_ = schema.Provider{Kind: types.ProviderKindGitLabOIDC}
	_ = schema.Identity{Kind: "aws/assume-role", Via: &schema.IdentityVia{Provider: ""}, Principal: map[string]any{}, Spec: map[string]any{}}
)

const ambientCacheRealm = "ambient-cache-test"

// ambientSTS is a mock STS endpoint that issues a session derived from the presented web identity token.
type ambientSTS struct {
	mu     sync.Mutex
	tokens []string
	url    string
}

func newAmbientSTS(t *testing.T) *ambientSTS {
	t.Helper()
	sts := &ambientSTS{}
	expiration := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !assert.NoError(t, r.ParseForm()) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, "AssumeRoleWithWebIdentity", r.Form.Get("Action"))
		token := r.Form.Get("WebIdentityToken")
		sts.mu.Lock()
		sts.tokens = append(sts.tokens, token)
		sts.mu.Unlock()
		w.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprintf(w, `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>%[1]s-key</AccessKeyId><SecretAccessKey>%[1]s-secret</SecretAccessKey><SessionToken>%[1]s-session</SessionToken><Expiration>%[2]s</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`, token, expiration)
	}))
	t.Cleanup(server.Close)
	sts.url = server.URL
	return sts
}

func (s *ambientSTS) exchanged() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tokens...)
}

// setupAmbientCacheTest isolates file storage and the process cache, and returns a factory for
// managers that share one realm, as jobs of one project on a shared runner do. identityCredentials
// sets the target identity's credentials section, for example its delivery mode; nil uses the default.
func setupAmbientCacheTest(t *testing.T, identityCredentials map[string]any) (*ambientSTS, func() types.AuthManager) {
	t.Helper()
	resetProcessCredentialCache()
	t.Cleanup(resetProcessCredentialCache)
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "ATMOS_XDG_CONFIG_HOME", "ATMOS_XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv("ATMOS_AUTH_REALM", "")
	for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE"} {
		t.Setenv(key, "")
	}
	sts := newAmbientSTS(t)
	config := &schema.AuthConfig{
		Realm:     ambientCacheRealm,
		Providers: map[string]schema.Provider{"gitlab": {Kind: types.ProviderKindGitLabOIDC}},
		Identities: map[string]schema.Identity{
			"runner": {
				Kind: "aws/assume-role", Via: &schema.IdentityVia{Provider: "gitlab"},
				Principal:   map[string]any{"assume_role": "arn:aws:iam::111111111111:role/Runner", "region": "eu-west-1"},
				Spec:        map[string]any{"endpoint_url": sts.url},
				Credentials: identityCredentials,
			},
		},
	}
	store := credentials.NewCredentialStoreWithConfig(&schema.AuthConfig{Keyring: schema.KeyringConfig{Type: "memory"}})
	return sts, func() types.AuthManager {
		m, err := NewAuthManager(config, store, validation.NewValidator(), &schema.ConfigAndStacksInfo{}, "")
		require.NoError(t, err)
		return m
	}
}

// TestAmbientChainIgnoresSessionsFromEarlierProcesses covers a shared CI runner: a later job must not
// reuse an earlier job's still-valid session from disk, and must present its own token to STS.
func TestAmbientChainIgnoresSessionsFromEarlierProcesses(t *testing.T) {
	sts, newManager := setupAmbientCacheTest(t, nil)
	ctx := context.Background()

	// Job A authenticates and leaves a valid profile session on disk.
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")
	_, err := newManager().Authenticate(ctx, "runner")
	require.NoError(t, err)
	files, err := awsCloud.NewAWSFileManager("", ambientCacheRealm)
	require.NoError(t, err)
	require.FileExists(t, files.GetCredentialsPath("gitlab"), "precondition: job A wrote a profile session")

	// Job B is a new process without its own token.
	resetProcessCredentialCache()
	t.Setenv("ATMOS_OIDC_TOKEN", "")
	jobB := newManager()
	_, err = jobB.GetCachedCredentials(ctx, "runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound, "job A's session must not satisfy job B's cache check")
	_, err = jobB.Authenticate(ctx, "runner")
	require.Error(t, err, "without its own token, job B cannot authenticate")

	// With its own token, job B exchanges it and receives its own session.
	t.Setenv("ATMOS_OIDC_TOKEN", "job-b")
	info, err := jobB.Authenticate(ctx, "runner")
	require.NoError(t, err)
	require.IsType(t, &types.AWSCredentials{}, info.Credentials)
	assert.Equal(t, "job-b-key", info.Credentials.(*types.AWSCredentials).AccessKeyID)
	assert.Equal(t, []string{"job-a", "job-b"}, sts.exchanged())
}

// TestAmbientChainReusesSessionWithinProcess verifies that callers falling back from GetCachedCredentials
// to Authenticate do not exchange the token again within one process, including with a new manager
// as a later workflow step creates.
func TestAmbientChainReusesSessionWithinProcess(t *testing.T) {
	sts, newManager := setupAmbientCacheTest(t, nil)
	ctx := context.Background()
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

	first := newManager()
	_, err := first.Authenticate(ctx, "runner")
	require.NoError(t, err)
	cached, err := first.GetCachedCredentials(ctx, "runner")
	require.NoError(t, err, "a session this process authenticated is returned passively")
	assert.Equal(t, "job-a-key", cached.Credentials.(*types.AWSCredentials).AccessKeyID)

	for _, m := range []types.AuthManager{first, newManager()} {
		info, err := m.Authenticate(ctx, "runner")
		require.NoError(t, err)
		assert.Equal(t, "job-a-key", info.Credentials.(*types.AWSCredentials).AccessKeyID)
	}
	assert.Equal(t, []string{"job-a"}, sts.exchanged(), "the process cache serves repeated authentication")
}

// TestAmbientChainInheritedHookAfterComponentAuth covers an inherited hook identity: after the
// component authenticates, the hook builds its own manager and makes only the passive cache check.
// It must receive the component's session from the process cache without authenticating again,
// and its environment handoff must deliver that same session in both delivery modes.
func TestAmbientChainInheritedHookAfterComponentAuth(t *testing.T) {
	for _, delivery := range []string{"profile", "env"} {
		t.Run(delivery, func(t *testing.T) {
			sts, newManager := setupAmbientCacheTest(t, map[string]any{"delivery": delivery})
			ctx := context.Background()
			t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

			_, err := newManager().Authenticate(ctx, "runner")
			require.NoError(t, err, "component authentication")

			// The passive check must adopt the session without publishing it again, so it does not
			// depend on permission to rewrite a profile that is already valid.
			var credentialsPath string
			old := time.Now().Add(-time.Hour).Truncate(time.Second)
			if delivery == "profile" {
				files, err := awsCloud.NewAWSFileManager("", ambientCacheRealm)
				require.NoError(t, err)
				credentialsPath = files.GetCredentialsPath("gitlab")
				require.FileExists(t, credentialsPath, "precondition: component published the profile")
				require.NoError(t, os.Chtimes(credentialsPath, old, old))
			}

			// Without a token, any authentication attempt by the hook would fail.
			t.Setenv("ATMOS_OIDC_TOKEN", "")
			hook := newManager()
			info, err := hook.GetCachedCredentials(ctx, "runner")
			require.NoError(t, err, "the hook's passive check must see the component's session")
			require.IsType(t, &types.AWSCredentials{}, info.Credentials)
			assert.Equal(t, "job-a-key", info.Credentials.(*types.AWSCredentials).AccessKeyID)

			env, err := hook.PrepareShellEnvironment(ctx, "runner", []string{"AWS_PROFILE=shared"})
			require.NoError(t, err, "the hook's environment handoff must succeed after the cache hit")
			got := map[string]string{}
			for _, kv := range env {
				if key, value, ok := strings.Cut(kv, "="); ok {
					got[key] = value
				}
			}
			if delivery == "env" {
				assert.Equal(t, "job-a-key", got["AWS_ACCESS_KEY_ID"], "env delivery hands over the approved session")
				assert.Equal(t, "job-a-session", got["AWS_SESSION_TOKEN"])
				assert.NotContains(t, got, "AWS_PROFILE", "env delivery must not select a shared profile")
			} else {
				assert.NotEqual(t, "shared", got["AWS_PROFILE"], "profile delivery selects the identity's profile")
				assert.NotEmpty(t, got["AWS_SHARED_CREDENTIALS_FILE"])
				stat, err := os.Stat(credentialsPath)
				require.NoError(t, err)
				assert.True(t, stat.ModTime().Equal(old), "the hook must not rewrite the published profile")
			}
			assert.Equal(t, []string{"job-a"}, sts.exchanged(), "the hook must not exchange a token")

			// A new process still cannot reuse the stored session.
			resetProcessCredentialCache()
			_, err = newManager().GetCachedCredentials(ctx, "runner")
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			assert.Equal(t, []string{"job-a"}, sts.exchanged())
		})
	}
}
