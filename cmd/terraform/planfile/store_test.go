package planfile

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// Compile-time guard so a rename of the planfile store configuration fields fails
// the build instead of silently skipping the behavior under test.
var _ = schema.PlanfilesConfig{Default: "", Priority: nil, Stores: nil}

// clearStoreEnv removes the environment variables that drive store detection.
func clearStoreEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ATMOS_PLANFILE_BUCKET", "")
	t.Setenv("ATMOS_PLANFILE_PREFIX", "")
	t.Setenv("GITHUB_ACTIONS", "")
}

// planfileConfig builds an Atmos configuration with planfile storage settings.
func planfileConfig(defaultStore string, priority []string, stores map[string]schema.PlanfileStoreSpec) *schema.AtmosConfiguration {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Components.Terraform.Planfiles = schema.PlanfilesConfig{
		Default:  defaultStore,
		Priority: priority,
		Stores:   stores,
	}
	return atmosConfig
}

func TestResolveStore(t *testing.T) {
	t.Run("explicit store name is used", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_ACTIONS", "true")

		store, selected, err := resolveStore(planfileConfig("", nil, map[string]schema.PlanfileStoreSpec{
			"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		}), "plans", false)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, "plans", selected.Name)
		assert.Equal(t, planfile.StoreSourceExplicit, selected.Source)
	})

	t.Run("explicit store type is used", func(t *testing.T) {
		clearStoreEnv(t)
		// The local backend creates its directory on construction; keep that out of
		// the source tree.
		t.Chdir(t.TempDir())

		store, selected, err := resolveStore(&schema.AtmosConfiguration{}, planfile.LocalStoreType, false)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, planfile.LocalStoreType, selected.Options.Type)
	})

	t.Run("unknown explicit store errors", func(t *testing.T) {
		clearStoreEnv(t)

		store, _, err := resolveStore(&schema.AtmosConfiguration{}, "does-not-exist", false)
		require.ErrorIs(t, err, errUtils.ErrPlanfileStoreNotFound)
		assert.Nil(t, store)
	})

	t.Run("configured priority is honored without --store", func(t *testing.T) {
		// The CLI used to consult only --store and the environment, so a
		// configured priority list was ignored here too.
		clearStoreEnv(t)
		t.Setenv("GITHUB_ACTIONS", "true")

		store, selected, err := resolveStore(planfileConfig("", []string{"plans"}, map[string]schema.PlanfileStoreSpec{
			"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		}), "", false)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, "plans", selected.Name)
		assert.Equal(t, planfile.StoreSourcePriority, selected.Source)
	})

	t.Run("configured default is honored without --store", func(t *testing.T) {
		clearStoreEnv(t)

		store, selected, err := resolveStore(planfileConfig("plans", nil, map[string]schema.PlanfileStoreSpec{
			"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		}), "", false)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, planfile.StoreSourceDefault, selected.Source)
	})

	t.Run("falls back to local storage", func(t *testing.T) {
		clearStoreEnv(t)
		t.Chdir(t.TempDir())

		store, selected, err := resolveStore(&schema.AtmosConfiguration{}, "", false)
		require.NoError(t, err)
		require.NotNil(t, store)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, planfile.StoreSourceFallback, selected.Source)
		assert.Equal(t, planfile.DefaultLocalPath, selected.Options.Options["path"])
	})
}

func TestCreateStore(t *testing.T) {
	clearStoreEnv(t)

	store, err := createStore(planfileConfig("", []string{"plans"}, map[string]schema.PlanfileStoreSpec{
		"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
	}), "")
	require.NoError(t, err)
	require.NotNil(t, store)
	assert.Equal(t, planfile.LocalStoreType, store.Name())
}

// clearAWSCredentials isolates the AWS default credential chain so a developer's or
// runner's credentials cannot make an S3 store look available.
func clearAWSCredentials(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE",
		"AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
}

// TestResolveStore_PriorityCredentialChecks verifies the CLI applies the same
// credential checks as the CI hooks, so both select the same store.
func TestResolveStore_PriorityCredentialChecks(t *testing.T) {
	t.Run("S3 without credentials is skipped for the next priority entry", func(t *testing.T) {
		clearStoreEnv(t)
		clearAWSCredentials(t)

		store, selected, err := resolveStore(planfileConfig("", []string{"s3", "plans"}, map[string]schema.PlanfileStoreSpec{
			"s3":    {Type: planfile.S3StoreType, Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
			"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		}), "", false)
		require.NoError(t, err)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
		assert.Equal(t, "plans", selected.Name)
	})

	t.Run("S3 with a store identity is not skipped", func(t *testing.T) {
		// Negative path: an identity is resolved when the backend is used, so ambient
		// credentials are not required.
		clearStoreEnv(t)
		clearAWSCredentials(t)
		stubIdentityAuth(t)

		store, selected, err := resolveStore(identityConfig(t, "aws-backend"), "", false)
		require.NoError(t, err)
		assert.Equal(t, planfile.S3StoreType, store.Name())
		assert.Equal(t, "s3", selected.Name)
	})

	t.Run("S3 with a non-AWS store identity is skipped", func(t *testing.T) {
		clearStoreEnv(t)
		clearAWSCredentials(t)
		stubIdentityAuth(t)

		store, _, err := resolveStore(identityConfig(t, "azure-plan"), "", false)
		require.NoError(t, err)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
	})

	githubConfig := func(t *testing.T) *schema.AtmosConfiguration {
		t.Helper()
		return planfileConfig("", []string{"github", "plans"}, map[string]schema.PlanfileStoreSpec{
			"github": {Type: planfile.GitHubStoreType, Options: map[string]any{"owner": "example", "repo": "repo"}},
			"plans":  {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		})
	}

	t.Run("upload skips GitHub without the Actions runtime API", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_TOKEN", "fixture-token")
		t.Setenv("ACTIONS_RUNTIME_TOKEN", "")
		t.Setenv("ACTIONS_RESULTS_URL", "")

		store, _, err := resolveStore(githubConfig(t), "", true)
		require.NoError(t, err)
		assert.Equal(t, planfile.LocalStoreType, store.Name())
	})

	t.Run("download uses GitHub with the API token alone", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_TOKEN", "fixture-token")
		t.Setenv("ACTIONS_RUNTIME_TOKEN", "")
		t.Setenv("ACTIONS_RESULTS_URL", "")

		store, _, err := resolveStore(githubConfig(t), "", false)
		require.NoError(t, err)
		assert.Equal(t, planfile.GitHubStoreType, store.Name())
	})

	t.Run("explicit --store bypasses the credential check", func(t *testing.T) {
		clearStoreEnv(t)
		clearAWSCredentials(t)

		store, selected, err := resolveStore(planfileConfig("", []string{"plans"}, map[string]schema.PlanfileStoreSpec{
			"s3":    {Type: planfile.S3StoreType, Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
			"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
		}), "s3", false)
		require.NoError(t, err)
		assert.Equal(t, planfile.S3StoreType, store.Name())
		assert.Equal(t, planfile.StoreSourceExplicit, selected.Source)
	})
}

// planfileStubAuthManager stands in for the auth manager; the resolver stub below
// never calls it.
type planfileStubAuthManager struct {
	authtypes.AuthManager
}

// capturingResolver records the identity a backend resolves with and stops before any
// real cloud call.
type capturingResolver struct {
	store.AuthContextResolver
	gotIdentity string
}

func (r *capturingResolver) ResolveAWSAuthContext(_ context.Context, identityName string) (*store.AWSAuthConfig, error) {
	r.gotIdentity = identityName
	return nil, errors.New("resolver stub: stop before real S3 call")
}

// stubIdentityAuth replaces the CLI's auth manager and resolver construction, returning
// the resolver so tests can see which identity the backend used.
func stubIdentityAuth(t *testing.T) *capturingResolver {
	t.Helper()
	resolver := &capturingResolver{}
	originalManager, originalResolver := newAuthManager, newIdentityResolver
	newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) {
		return &planfileStubAuthManager{}, nil
	}
	newIdentityResolver = func(authtypes.AuthManager, string) store.AuthContextResolver { return resolver }
	t.Cleanup(func() { newAuthManager, newIdentityResolver = originalManager, originalResolver })
	return resolver
}

// identityConfig builds `priority: [s3, plans]` with the given identity on the S3 store.
func identityConfig(t *testing.T, identity string) *schema.AtmosConfiguration {
	t.Helper()
	cfg := planfileConfig("", []string{"s3", "plans"}, map[string]schema.PlanfileStoreSpec{
		"s3":    {Type: planfile.S3StoreType, Identity: identity, Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
		"plans": {Type: planfile.LocalStoreType, Options: map[string]any{"path": t.TempDir()}},
	})
	cfg.Auth.Identities = map[string]schema.Identity{
		"aws-backend": {Kind: "aws/permission-set"},
		"azure-plan":  {Kind: "azure/subscription"},
	}
	return cfg
}

// TestCreateUploadStore_UsesStoreIdentity verifies that CLI uploads authenticate with
// the store's configured identity rather than the default AWS credential chain.
func TestCreateUploadStore_UsesStoreIdentity(t *testing.T) {
	clearStoreEnv(t)
	clearAWSCredentials(t)
	resolver := stubIdentityAuth(t)

	store, err := createUploadStore(identityConfig(t, "aws-backend"), "")
	require.NoError(t, err)
	require.Equal(t, planfile.S3StoreType, store.Name())

	// The first operation resolves credentials through the attached resolver.
	_, _ = store.Exists(t.Context(), "stack/component/sha.tfplan")
	assert.Equal(t, "aws-backend", resolver.gotIdentity)
}

func TestResolveStore_UnknownStoreIdentity(t *testing.T) {
	clearStoreEnv(t)
	stubIdentityAuth(t)

	store, _, err := resolveStore(identityConfig(t, "typo"), "", false)
	require.ErrorIs(t, err, errUtils.ErrIdentityNotInConfig)
	assert.Nil(t, store)
}

func TestResolveStore_AuthManagerFailure(t *testing.T) {
	clearStoreEnv(t)
	stubIdentityAuth(t)
	errManager := errors.New("keyring unavailable")
	newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) { return nil, errManager }

	// With only the identity-backed store configured, the manager failure is reported.
	cfg := identityConfig(t, "aws-backend")
	cfg.Components.Terraform.Planfiles.Priority = []string{"s3"}
	store, _, err := resolveStore(cfg, "", false)
	require.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
	require.ErrorIs(t, err, errManager)
	assert.Nil(t, store)
}

func TestDefaultKeyPattern(t *testing.T) {
	pattern := planfile.DefaultKeyPattern()
	assert.Contains(t, pattern.Pattern, "{{ .Stack }}")
	assert.Contains(t, pattern.Pattern, "{{ .Component }}")
	assert.Contains(t, pattern.Pattern, "{{ .SHA }}")
}
