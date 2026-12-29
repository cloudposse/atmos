package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
func setupAmbientCacheTest(t *testing.T, identityCredentials map[string]any) (*ambientSTS, func(...*schema.ConfigAndStacksInfo) types.AuthManager) {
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
			// downstream chains through runner (gitlab -> runner -> downstream).
			"downstream": {
				Kind: "aws/assume-role", Via: &schema.IdentityVia{Identity: "runner"},
				Principal: map[string]any{"assume_role": "arn:aws:iam::111111111111:role/Downstream", "region": "eu-west-1"},
				Spec:      map[string]any{"endpoint_url": sts.url},
			},
		},
	}
	store := credentials.NewCredentialStoreWithConfig(&schema.AuthConfig{Keyring: schema.KeyringConfig{Type: "memory"}})
	// The optional stack info stands in for a caller's component context.
	return sts, func(info ...*schema.ConfigAndStacksInfo) types.AuthManager {
		stackInfo := &schema.ConfigAndStacksInfo{}
		if len(info) > 0 {
			stackInfo = info[0]
		}
		m, err := NewAuthManager(config, store, validation.NewValidator(), stackInfo, "")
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
			got := envMap(env)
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

// envMap parses a KEY=VALUE environment list.
func envMap(env []string) map[string]string {
	got := map[string]string{}
	for _, kv := range env {
		if key, value, ok := strings.Cut(kv, "="); ok {
			got[key] = value
		}
	}
	return got
}

// TestAmbientChainAdoptionKeepsComponentRegion verifies that adopting a process-cached session for env
// delivery resolves the region as post-authentication does, so a component-selected region is kept.
func TestAmbientChainAdoptionKeepsComponentRegion(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, map[string]any{"delivery": "env"})
	ctx := context.Background()
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")
	_, err := newManager().Authenticate(ctx, "runner")
	require.NoError(t, err)

	component := &schema.ConfigAndStacksInfo{ComponentAuthSection: map[string]any{
		"identities": map[string]any{"runner": map[string]any{"region": "us-west-2"}},
	}}
	for name, tc := range map[string]struct {
		info   *schema.ConfigAndStacksInfo
		region string
	}{
		"component override": {info: component, region: "us-west-2"},
		"no override":        {info: &schema.ConfigAndStacksInfo{}, region: "eu-west-1"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newManager(tc.info)
			_, err := m.GetCachedCredentials(ctx, "runner")
			require.NoError(t, err)
			env, err := m.PrepareShellEnvironment(ctx, "runner", nil)
			require.NoError(t, err)
			assert.Equal(t, tc.region, envMap(env)["AWS_REGION"])
		})
	}
}

// TestAmbientChainLogoutForgetsProcessSession verifies that logout removes the identity's
// process-cached session, so a passive check cannot adopt and export the logged-out session.
func TestAmbientChainLogoutForgetsProcessSession(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, map[string]any{"delivery": "env"})
	ctx := context.Background()
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")
	m := newManager()
	_, err := m.Authenticate(ctx, "runner")
	require.NoError(t, err)
	_, err = newManager().GetCachedCredentials(ctx, "runner")
	require.NoError(t, err, "precondition: the session is adoptable before logout")

	require.NoError(t, m.Logout(ctx, "runner", false))

	for name, caller := range map[string]types.AuthManager{"same manager": m, "new manager": newManager()} {
		t.Run(name, func(t *testing.T) {
			_, err := caller.GetCachedCredentials(ctx, "runner")
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			env, err := caller.PrepareShellEnvironment(ctx, "runner", nil)
			if err == nil {
				assert.NotEqual(t, "job-a-key", envMap(env)["AWS_ACCESS_KEY_ID"], "a logged-out session must not be exported")
			}
		})
	}
}

// TestAmbientChainPassiveLookupIgnoresRefreshMargin verifies that a passive caller, which cannot
// reacquire credentials, still receives an unexpired session inside the refresh margin, and that an
// expired session is refused.
func TestAmbientChainPassiveLookupIgnoresRefreshMargin(t *testing.T) {
	for name, tc := range map[string]struct {
		remaining time.Duration
		valid     bool
	}{
		"inside refresh margin": {remaining: time.Minute, valid: true},
		"expired":               {remaining: -time.Minute, valid: false},
	} {
		t.Run(name, func(t *testing.T) {
			_, newManager := setupAmbientCacheTest(t, nil)
			ctx := context.Background()
			t.Setenv("ATMOS_OIDC_TOKEN", "job-a")
			_, err := newManager().Authenticate(ctx, "runner")
			require.NoError(t, err)

			// Shorten the cached session's lifetime.
			var key string
			processCredentialCache.Range(func(k, _ any) bool {
				key = k.(string)
				return false
			})
			require.NotEmpty(t, key, "precondition: component authentication filled the process cache")
			entry, _ := processCredentialCache.Load(key)
			short := *entry.(*processCachedCreds).credentials.(*types.AWSCredentials)
			short.Expiration = time.Now().Add(tc.remaining).UTC().Format(time.RFC3339)
			processCredentialCache.Store(key, &processCachedCreds{credentials: &short, delivered: true})

			t.Setenv("ATMOS_OIDC_TOKEN", "")
			_, err = newManager().GetCachedCredentials(ctx, "runner")
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
			}
		})
	}
}

// seedProcessSession stores a delivered session in the process cache for the identity's chain, as
// an earlier, completed authentication in this process would.
func seedProcessSession(t *testing.T, m types.AuthManager, identity string, creds types.ICredentials) {
	t.Helper()
	mm, ok := m.(*manager)
	require.True(t, ok)
	chain, err := mm.buildAuthenticationChain(identity)
	require.NoError(t, err)
	mm.chain = chain
	key := mm.chainCacheKey()
	require.NotEmpty(t, key)
	processCredentialCache.Store(key, &processCachedCreds{credentials: creds, delivered: true})
	t.Cleanup(func() { processCredentialCache.Delete(key) })
}

func testSession(key string) *types.AWSCredentials {
	return &types.AWSCredentials{
		AccessKeyID: key, SecretAccessKey: key + "-secret", SessionToken: key + "-session", Region: "eu-west-1",
		Expiration: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}
}

// TestAmbientChainFailedPublicationIsNotReady verifies that when the profile write fails after STS
// issued a session, a passive check does not report the identity as ready.
func TestAmbientChainFailedPublicationIsNotReady(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, nil)
	ctx := context.Background()
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

	// A regular file where the provider's AWS files directory belongs makes the profile write fail.
	files, err := awsCloud.NewAWSFileManager("", ambientCacheRealm)
	require.NoError(t, err)
	blocker := filepath.Dir(files.GetCredentialsPath("gitlab"))
	require.NoError(t, os.MkdirAll(filepath.Dir(blocker), 0o700))
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))

	_, err = newManager().Authenticate(ctx, "runner")
	require.Error(t, err, "precondition: profile publication fails")

	_, err = newManager().GetCachedCredentials(ctx, "runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound)
}

// TestNonAmbientEnvDeliveryAdoptsProcessSession covers an inherited hook for a non-ambient chain with
// env delivery: its fresh manager must adopt the session this process authenticated, since the
// session lives only in memory, while stored base keys are still never returned.
func TestNonAmbientEnvDeliveryAdoptsProcessSession(t *testing.T) {
	resetProcessCredentialCache()
	t.Cleanup(resetProcessCredentialCache)
	config := &schema.AuthConfig{
		Realm: ambientCacheRealm,
		Identities: map[string]schema.Identity{
			"target": {Kind: "aws/user", Credentials: map[string]any{"delivery": "env"}, Principal: map[string]any{"region": "eu-west-1"}},
		},
	}
	store := credentials.NewCredentialStoreWithConfig(&schema.AuthConfig{Keyring: schema.KeyringConfig{Type: "memory"}})
	newManager := func() types.AuthManager {
		m, err := NewAuthManager(config, store, validation.NewValidator(), &schema.ConfigAndStacksInfo{}, "")
		require.NoError(t, err)
		return m
	}
	ctx := context.Background()

	_, err := newManager().GetCachedCredentials(ctx, "target")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound, "precondition: no session before authentication")

	seedProcessSession(t, newManager(), "target", testSession("component-key"))
	hook := newManager()
	_, err = hook.GetCachedCredentials(ctx, "target")
	require.NoError(t, err)
	env, err := hook.PrepareShellEnvironment(ctx, "target", nil)
	require.NoError(t, err)
	assert.Equal(t, "component-key", envMap(env)["AWS_ACCESS_KEY_ID"])
}

// TestPassiveProcessHitBindsIdentityForWhoami verifies that a passive process-cache hit on a fresh
// manager binds the identity to its chain, so a profile-delivered chained identity reports its
// whoami environment.
func TestPassiveProcessHitBindsIdentityForWhoami(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, nil)
	seedProcessSession(t, newManager(), "downstream", testSession("downstream-key"))

	info, err := newManager().GetCachedCredentials(context.Background(), "downstream")
	require.NoError(t, err)
	assert.NotEmpty(t, info.Environment["AWS_PROFILE"], "whoami environment must resolve on a fresh manager")
}

// TestPassiveLookupWaitsForDelivery verifies that a chain session cached before the target's
// post-authentication completes (for example while its profile is still being written) is not
// served to a passive check on another manager until delivery finishes.
func TestPassiveLookupWaitsForDelivery(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, nil)
	ctx := context.Background()
	t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

	// Run only the chain step of an authentication, as a concurrent manager would be mid-way.
	authenticating, ok := newManager().(*manager)
	require.True(t, ok)
	chain, err := authenticating.buildAuthenticationChain("runner")
	require.NoError(t, err)
	authenticating.chain = chain
	_, err = authenticating.authenticateChain(ctx, "runner")
	require.NoError(t, err)
	_, cached := processCredentialCache.Load(authenticating.chainCacheKey())
	require.True(t, cached, "precondition: the chain session is in the process cache")

	_, err = newManager().GetCachedCredentials(ctx, "runner")
	require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound, "an undelivered session must not be served")

	// Once an authentication completes delivery, passive checks see the session.
	_, err = newManager().Authenticate(ctx, "runner")
	require.NoError(t, err)
	_, err = newManager().GetCachedCredentials(ctx, "runner")
	require.NoError(t, err)
}

// TestFailedDeliveryKeepsOtherManagersSession covers two managers sharing one cached chain entry:
// one completes delivery and the other fails. In either completion order, the failure must not
// remove the successful session, so passive lookups still see it.
func TestFailedDeliveryKeepsOtherManagersSession(t *testing.T) {
	for name, successFirst := range map[string]bool{"success first": true, "failure first": false} {
		t.Run(name, func(t *testing.T) {
			_, newManager := setupAmbientCacheTest(t, nil)
			ctx := context.Background()
			t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

			// Both managers run the chain step, so they hold the same cache entry.
			chainStep := func() *manager {
				m, ok := newManager().(*manager)
				require.True(t, ok)
				chain, err := m.buildAuthenticationChain("runner")
				require.NoError(t, err)
				m.chain = chain
				_, err = m.authenticateChain(ctx, "runner")
				require.NoError(t, err)
				return m
			}
			failing, succeeding := chainStep(), chainStep()
			require.Same(t, failing.lastChainEntry, succeeding.lastChainEntry, "precondition: the managers share the entry")

			if successFirst {
				succeeding.markProcessCacheDelivered()
				failing.discardUndeliveredChainEntry()
			} else {
				failing.discardUndeliveredChainEntry()
				succeeding.markProcessCacheDelivered()
			}

			info, err := newManager().GetCachedCredentials(ctx, "runner")
			require.NoError(t, err, "the successful delivery must stay passively available")
			assert.Equal(t, "job-a-key", info.Credentials.(*types.AWSCredentials).AccessKeyID)
		})
	}
}

// TestActiveRefreshKeepsDeliveredSessionForPassiveLookups covers a delivered session inside the
// refresh margin: an active lookup re-authenticates, and if that renewal fails, an inherited hook's
// passive lookup must still receive the unexpired session.
func TestActiveRefreshKeepsDeliveredSessionForPassiveLookups(t *testing.T) {
	_, newManager := setupAmbientCacheTest(t, nil)
	ctx := context.Background()

	session := testSession("near-expiry")
	session.Expiration = time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	require.Less(t, time.Minute, minCredentialValidityBuffer, "precondition: the session is inside the refresh margin")
	seedProcessSession(t, newManager(), "runner", session)

	// The renewal fails because no OIDC token is available.
	t.Setenv("ATMOS_OIDC_TOKEN", "")
	_, err := newManager().Authenticate(ctx, "runner")
	require.Error(t, err, "precondition: the renewal fails")

	info, err := newManager().GetCachedCredentials(ctx, "runner")
	require.NoError(t, err, "the delivered, unexpired session must stay passively available")
	assert.Equal(t, "near-expiry", info.Credentials.(*types.AWSCredentials).AccessKeyID)
}

// TestLogoutPreventsPrePublisherRestore covers a logout that removes a chain entry while another
// manager is still delivering it. Whether or not a third manager's delivery failed first, the
// pending publisher must not restore the logged-out session.
func TestLogoutPreventsPrePublisherRestore(t *testing.T) {
	for name, failureFirst := range map[string]bool{"without failure": false, "after failure": true} {
		t.Run(name, func(t *testing.T) {
			_, newManager := setupAmbientCacheTest(t, nil)
			ctx := context.Background()
			t.Setenv("ATMOS_OIDC_TOKEN", "job-a")

			chainStep := func() *manager {
				m, ok := newManager().(*manager)
				require.True(t, ok)
				chain, err := m.buildAuthenticationChain("runner")
				require.NoError(t, err)
				m.chain = chain
				_, err = m.authenticateChain(ctx, "runner")
				require.NoError(t, err)
				return m
			}
			publisher, failing := chainStep(), chainStep()
			require.Same(t, publisher.lastChainEntry, failing.lastChainEntry, "precondition: the managers share the entry")

			if failureFirst {
				failing.discardUndeliveredChainEntry()
			}
			logout, ok := newManager().(*manager)
			require.True(t, ok)
			logout.forgetProcessCachedIdentity("runner")
			publisher.markProcessCacheDelivered()

			_, err := newManager().GetCachedCredentials(ctx, "runner")
			require.ErrorIs(t, err, errUtils.ErrNoCredentialsFound, "a logged-out session must not be restored")
		})
	}
}
