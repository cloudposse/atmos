package planfile

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guard so a rename of the planfile store configuration fields fails
// the build instead of silently skipping the behavior under test.
var _ = schema.PlanfileStoreSpec{Type: "", Options: nil, Identity: ""}

// clearStoreEnv removes the environment variables that drive store detection and
// credential checks, so a developer's or runner's environment cannot change the result.
func clearStoreEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"ATMOS_PLANFILE_BUCKET", "ATMOS_PLANFILE_PREFIX", "GITHUB_ACTIONS", "GITEA_ACTIONS", "GITHUB_REPOSITORY",
		"ATMOS_CI_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "ACTIONS_RUNTIME_TOKEN", "ACTIONS_RESULTS_URL",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE",
		"AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
}

// planfilesConfig builds an Atmos configuration with planfile storage settings.
func planfilesConfig(defaultStore string, priority []string, stores map[string]schema.PlanfileStoreSpec) *schema.AtmosConfiguration {
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Components.Terraform.Planfiles = schema.PlanfilesConfig{
		Default:  defaultStore,
		Priority: priority,
		Stores:   stores,
	}
	atmosConfig.Auth.Identities = map[string]schema.Identity{
		"aws-backend": {Kind: "aws/permission-set"},
	}
	return atmosConfig
}

// localStores returns two configured local stores with distinct directories, so a
// test can tell from the selected options which one was chosen.
func localStores(t *testing.T) map[string]schema.PlanfileStoreSpec {
	t.Helper()
	return map[string]schema.PlanfileStoreSpec{
		"primary":   {Type: "local/dir", Options: map[string]any{"path": filepath.Join(t.TempDir(), "primary")}},
		"secondary": {Type: "local/dir", Options: map[string]any{"path": filepath.Join(t.TempDir(), "secondary")}},
	}
}

func TestSelectStore_Environment(t *testing.T) {
	t.Run("explicit S3 store type", func(t *testing.T) {
		// A bare store type carries no options, so the S3 backend rejects it for its
		// missing bucket: proof that the type, not the environment, was selected.
		clearStoreEnv(t)
		t.Setenv("ATMOS_PLANFILE_BUCKET", "env-bucket")

		_, err := selectStore(&schema.AtmosConfiguration{}, "aws/s3", false)
		require.ErrorContains(t, err, "bucket is required for S3 store")
	})

	t.Run("explicit local store type", func(t *testing.T) {
		clearStoreEnv(t)
		t.Chdir(t.TempDir())

		selected, err := selectStore(&schema.AtmosConfiguration{}, "local/dir", false)
		require.NoError(t, err)
		assert.Equal(t, "local/dir", selected.Options.Type)
	})

	t.Run("S3 from environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("ATMOS_PLANFILE_BUCKET", "my-bucket")
		t.Setenv("ATMOS_PLANFILE_PREFIX", "planfiles")
		t.Setenv("AWS_REGION", "us-east-1")

		selected, err := selectStore(nil, "", false)
		require.NoError(t, err)
		assert.Equal(t, "aws/s3", selected.Options.Type)
		assert.Equal(t, "my-bucket", selected.Options.Options["bucket"])
		assert.Equal(t, "planfiles", selected.Options.Options["prefix"])
		assert.Equal(t, "us-east-1", selected.Options.Options["region"])
	})

	t.Run("GitHub Actions environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_TOKEN", "fixture-token")
		t.Setenv("GITHUB_REPOSITORY", "example/repo")

		selected, err := selectStore(nil, "", false)
		require.NoError(t, err)
		assert.Equal(t, "github/artifacts", selected.Options.Type)
	})

	t.Run("Gitea Actions does not select GitHub artifacts", func(t *testing.T) {
		// Gitea sets GITHUB_ACTIONS for compatibility but has no GitHub artifact API.
		clearStoreEnv(t)
		t.Chdir(t.TempDir())
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITEA_ACTIONS", "true")

		selected, err := selectStore(nil, "", false)
		require.NoError(t, err)
		assert.Equal(t, "local/dir", selected.Options.Type)
	})

	t.Run("default to local", func(t *testing.T) {
		clearStoreEnv(t)
		t.Chdir(t.TempDir())

		selected, err := selectStore(nil, "", false)
		require.NoError(t, err)
		assert.Equal(t, "local/dir", selected.Options.Type)
		assert.Equal(t, ".atmos/planfiles", selected.Options.Options["path"])
	})

	t.Run("S3 env takes precedence over GitHub Actions", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("ATMOS_PLANFILE_BUCKET", "my-bucket")
		t.Setenv("GITHUB_ACTIONS", "true")

		selected, err := selectStore(nil, "", false)
		require.NoError(t, err)
		assert.Equal(t, "aws/s3", selected.Options.Type)
	})

	t.Run("explicit store overrides environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Chdir(t.TempDir())
		t.Setenv("ATMOS_PLANFILE_BUCKET", "my-bucket")
		t.Setenv("GITHUB_ACTIONS", "true")

		selected, err := selectStore(&schema.AtmosConfiguration{}, "local/dir", false)
		require.NoError(t, err)
		assert.Equal(t, "local/dir", selected.Options.Type)
	})
}

// TestSelectStore_Configuration covers the bug this change fixes: the CLI ignored
// `planfiles.default` and `planfiles.priority` and used environment detection.
func TestSelectStore_Configuration(t *testing.T) {
	t.Run("default is honored over the environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("ATMOS_PLANFILE_BUCKET", "env-bucket")
		t.Setenv("GITHUB_ACTIONS", "true")
		stores := localStores(t)

		selected, err := selectStore(planfilesConfig("secondary", nil, stores), "", false)
		require.NoError(t, err)
		assert.Equal(t, stores["secondary"].Options["path"], selected.Options.Options["path"])
	})

	t.Run("priority is honored over the environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("ATMOS_PLANFILE_BUCKET", "env-bucket")
		stores := localStores(t)

		selected, err := selectStore(planfilesConfig("", []string{"primary", "secondary"}, stores), "", false)
		require.NoError(t, err)
		assert.Equal(t, stores["primary"].Options["path"], selected.Options.Options["path"])
	})

	t.Run("priority skips a store without credentials", func(t *testing.T) {
		clearStoreEnv(t)
		stores := localStores(t)
		stores["s3"] = schema.PlanfileStoreSpec{Type: "aws/s3", Options: map[string]any{"bucket": "plans", "region": "us-east-1"}}

		selected, err := selectStore(planfilesConfig("", []string{"s3", "primary"}, stores), "", false)
		require.NoError(t, err)
		assert.Equal(t, stores["primary"].Options["path"], selected.Options.Options["path"])
	})

	t.Run("upload skips GitHub without the Actions runtime API", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_TOKEN", "fixture-token")
		stores := localStores(t)
		stores["github"] = schema.PlanfileStoreSpec{Type: "github/artifacts", Options: map[string]any{"owner": "example", "repo": "repo"}}
		config := planfilesConfig("", []string{"github", "primary"}, stores)

		upload, err := selectStore(config, "", true)
		require.NoError(t, err)
		assert.Equal(t, "local/dir", upload.Options.Type)

		// A download can use the API token alone.
		download, err := selectStore(config, "", false)
		require.NoError(t, err)
		assert.Equal(t, "github/artifacts", download.Options.Type)
		assert.Equal(t, "example", download.Options.Options["owner"])
	})

	t.Run("--store selects a configured store over default", func(t *testing.T) {
		clearStoreEnv(t)
		stores := localStores(t)

		selected, err := selectStore(planfilesConfig("primary", nil, stores), "secondary", false)
		require.NoError(t, err)
		assert.Equal(t, stores["secondary"].Options["path"], selected.Options.Options["path"])
	})

	t.Run("missing default fails instead of using the environment", func(t *testing.T) {
		clearStoreEnv(t)
		t.Setenv("GITHUB_ACTIONS", "true")

		_, err := selectStore(planfilesConfig("missing", nil, localStores(t)), "", false)
		require.ErrorIs(t, err, errUtils.ErrArtifactStoreNotFound)
	})

	t.Run("selection does not modify the loaded configuration", func(t *testing.T) {
		clearStoreEnv(t)
		stores := localStores(t)
		config := planfilesConfig("primary", nil, stores)
		want := stores["primary"].Options["path"]

		selected, err := selectStore(config, "", false)
		require.NoError(t, err)
		selected.Options.Options["path"] = "changed"
		assert.Equal(t, want, config.Components.Terraform.Planfiles.Stores["primary"].Options["path"])
	})
}

// errStopBeforeS3 short-circuits authentication before any real AWS call.
var errStopBeforeS3 = errors.New("stop before real S3 call")

// expectIdentityAuth installs a generated auth manager mock that expects the store
// to authenticate with identity, then stops before any network request.
func expectIdentityAuth(t *testing.T, identity string) {
	t.Helper()
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	manager.EXPECT().AuthenticateIsolated(gomock.Any(), identity).Return(nil, errStopBeforeS3)

	original := newAuthManager
	newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) { return manager, nil }
	t.Cleanup(func() { newAuthManager = original })
}

// identityStores returns an S3 store with a configured identity plus two local stores.
func identityStores(t *testing.T, identity string) map[string]schema.PlanfileStoreSpec {
	t.Helper()
	stores := localStores(t)
	stores["s3"] = schema.PlanfileStoreSpec{
		Type: "aws/s3", Identity: identity, Options: map[string]any{"bucket": "plans", "region": "us-east-1"},
	}
	return stores
}

// TestSelectStore_Identity verifies the CLI authenticates a store with its configured
// identity instead of the default AWS credential chain.
func TestSelectStore_Identity(t *testing.T) {
	cases := []struct {
		name          string
		defaultStore  string
		priority      []string
		storeName     string
		requireUpload bool
	}{
		{name: "default store", defaultStore: "s3"},
		{name: "priority store without ambient credentials", priority: []string{"s3", "primary"}, requireUpload: true},
		{name: "named --store", defaultStore: "primary", storeName: "s3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearStoreEnv(t)
			expectIdentityAuth(t, "aws-backend")

			config := planfilesConfig(tc.defaultStore, tc.priority, identityStores(t, "aws-backend"))
			selected, err := selectStore(config, tc.storeName, tc.requireUpload)
			require.NoError(t, err)
			require.Equal(t, "aws/s3", selected.Options.Type)
			assert.Equal(t, "aws-backend", selected.Options.Identity)

			// The first S3 operation authenticates through the store's identity.
			_, err = selected.Store.Exists(context.Background(), "stack/component/sha.tfplan")
			require.Error(t, err)
			assert.True(t, strings.Contains(err.Error(), errStopBeforeS3.Error()), err.Error())
		})
	}

	t.Run("unknown store identity is rejected", func(t *testing.T) {
		clearStoreEnv(t)
		original := newAuthManager
		newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) {
			return authtypes.NewMockAuthManager(gomock.NewController(t)), nil
		}
		t.Cleanup(func() { newAuthManager = original })

		_, err := selectStore(planfilesConfig("s3", nil, identityStores(t, "typo")), "", false)
		require.ErrorIs(t, err, errUtils.ErrIdentityNotInConfig)
	})

	t.Run("auth manager failure is reported", func(t *testing.T) {
		clearStoreEnv(t)
		errManager := errors.New("keyring unavailable")
		original := newAuthManager
		newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) { return nil, errManager }
		t.Cleanup(func() { newAuthManager = original })

		_, err := selectStore(planfilesConfig("s3", nil, identityStores(t, "aws-backend")), "", false)
		require.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
		require.ErrorIs(t, err, errManager)
	})

	// An auth manager failure only matters for a store whose own identity it would
	// authenticate. Selecting any other store must not build the manager at all.
	t.Run("auth manager failure does not block other stores", func(t *testing.T) {
		for _, tc := range []struct {
			name, defaultStore, storeName string
			priority                      []string
			wantType                      string
		}{
			{name: "explicit local type", defaultStore: "s3", storeName: "local/dir", wantType: "local/dir"},
			{name: "explicit configured store", defaultStore: "s3", storeName: "primary", wantType: "local/dir"},
			{name: "default without identity", defaultStore: "primary", wantType: "local/dir"},
			{name: "priority without the identity store", priority: []string{"secondary", "primary"}, wantType: "local/dir"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clearStoreEnv(t)
				t.Chdir(t.TempDir())
				original := newAuthManager
				newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) {
					t.Fatal("auth manager must not be built for a store without its own identity")
					return nil, nil
				}
				t.Cleanup(func() { newAuthManager = original })

				config := planfilesConfig(tc.defaultStore, tc.priority, identityStores(t, "aws-backend"))
				selected, err := selectStore(config, tc.storeName, false)
				require.NoError(t, err)
				assert.Equal(t, tc.wantType, selected.Options.Type)
			})
		}
	})

	t.Run("auth manager failure is reported for a priority identity store", func(t *testing.T) {
		clearStoreEnv(t)
		errManager := errors.New("keyring unavailable")
		original := newAuthManager
		newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) { return nil, errManager }
		t.Cleanup(func() { newAuthManager = original })

		config := planfilesConfig("", []string{"s3", "primary"}, identityStores(t, "aws-backend"))
		_, err := selectStore(config, "", true)
		require.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
		require.ErrorIs(t, err, errManager)
	})

	t.Run("no auth manager is built without store identities", func(t *testing.T) {
		clearStoreEnv(t)
		original := newAuthManager
		newAuthManager = func(*schema.AuthConfig, string) (authtypes.AuthManager, error) {
			t.Fatal("auth manager must not be built when no store sets an identity")
			return nil, nil
		}
		t.Cleanup(func() { newAuthManager = original })

		_, err := selectStore(planfilesConfig("primary", nil, localStores(t)), "", false)
		require.NoError(t, err)
	})
}

// TestSelectStore_MatchesCIHookSelection verifies the CLI selects the same store as
// the CI hooks for the same configuration and operation. The CI hooks select through
// ci.SelectPlanfileStore (see TestCreatePlanfileStore_UsesSharedSelection in pkg/ci).
func TestSelectStore_MatchesCIHookSelection(t *testing.T) {
	cases := []struct {
		name          string
		defaultStore  string
		priority      []string
		env           map[string]string
		requireUpload bool
	}{
		{name: "default", defaultStore: "secondary", priority: []string{"primary"}},
		{name: "priority", priority: []string{"secondary", "primary"}},
		{name: "priority skips unavailable S3", priority: []string{"s3", "secondary"}},
		{name: "upload skips GitHub without runtime API", priority: []string{"github", "primary"}, env: map[string]string{"GITHUB_TOKEN": "t"}, requireUpload: true},
		{name: "download uses GitHub with a token", priority: []string{"github", "primary"}, env: map[string]string{"GITHUB_TOKEN": "t"}},
		{name: "S3 from environment", env: map[string]string{"ATMOS_PLANFILE_BUCKET": "env-bucket"}},
		{name: "local fallback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearStoreEnv(t)
			t.Chdir(t.TempDir())
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			stores := localStores(t)
			stores["s3"] = schema.PlanfileStoreSpec{Type: "aws/s3", Options: map[string]any{"bucket": "plans", "region": "us-east-1"}}
			stores["github"] = schema.PlanfileStoreSpec{Type: "github/artifacts", Options: map[string]any{"owner": "example", "repo": "repo"}}
			config := planfilesConfig(tc.defaultStore, tc.priority, stores)

			cli, err := selectStore(config, "", tc.requireUpload)
			require.NoError(t, err)
			hook, err := ci.SelectPlanfileStore(config, ci.WithPlanfileUpload(tc.requireUpload))
			require.NoError(t, err)

			assert.Equal(t, comparableOptions(hook.Options), comparableOptions(cli.Options))
		})
	}
}

// comparableOptions strips fields that hold per-call objects (resolvers, config pointers).
func comparableOptions(opts artifact.StoreOptions) artifact.StoreOptions {
	return artifact.StoreOptions{Type: opts.Type, Options: opts.Options, Identity: opts.Identity}
}

func TestDefaultKeyPattern(t *testing.T) {
	pattern := planfile.DefaultKeyPattern()
	assert.Contains(t, pattern.Pattern, "{{ .Stack }}")
	assert.Contains(t, pattern.Pattern, "{{ .Component }}")
	assert.Contains(t, pattern.Pattern, "{{ .SHA }}")
}
