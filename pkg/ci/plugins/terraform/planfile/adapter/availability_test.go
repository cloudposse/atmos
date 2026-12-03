package adapter

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// stubResolver satisfies store.AuthContextResolver; availability checks only need one
// to be attached, never called.
type stubResolver struct {
	store.AuthContextResolver
}

// stubAmbientAWSCredentials replaces the AWS default-chain lookup for one test.
func stubAmbientAWSCredentials(t *testing.T, available bool) {
	t.Helper()
	original := ambientAWSCredentials
	ambientAWSCredentials = func(context.Context) bool { return available }
	t.Cleanup(func() { ambientAWSCredentials = original })
}

func clearGitHubCredentials(t *testing.T) {
	t.Helper()
	for _, name := range []string{"ATMOS_CI_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "ACTIONS_RUNTIME_TOKEN", "ACTIONS_RESULTS_URL"} {
		t.Setenv(name, "")
	}
}

func TestCredentialsAvailable(t *testing.T) {
	t.Run("GitHub token", func(t *testing.T) {
		clearGitHubCredentials(t)
		t.Setenv("ATMOS_CI_GITHUB_TOKEN", "fixture-token")
		assert.True(t, CredentialsAvailable(t.Context(), &planfile.StoreOptions{Type: planfile.GitHubStoreType}, false))
	})

	t.Run("GitHub without a token", func(t *testing.T) {
		clearGitHubCredentials(t)
		assert.False(t, CredentialsAvailable(t.Context(), &planfile.StoreOptions{Type: planfile.GitHubStoreType}, false))
	})

	t.Run("GitHub upload needs the Actions runtime API", func(t *testing.T) {
		clearGitHubCredentials(t)
		t.Setenv("GITHUB_TOKEN", "fixture-token")
		opts := &planfile.StoreOptions{Type: planfile.GitHubStoreType}
		assert.False(t, CredentialsAvailable(t.Context(), opts, true))

		t.Setenv("ACTIONS_RUNTIME_TOKEN", "fixture-runtime")
		t.Setenv("ACTIONS_RESULTS_URL", "https://results.example.com")
		assert.True(t, CredentialsAvailable(t.Context(), opts, true))
	})

	t.Run("AWS default credential chain", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "fixture-access-key")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-secret-key")
		t.Setenv("AWS_PROFILE", "")
		t.Setenv("AWS_DEFAULT_PROFILE", "")
		t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
		assert.True(t, CredentialsAvailable(t.Context(), &planfile.StoreOptions{Type: planfile.S3StoreType}, false))
	})

	t.Run("S3 without ambient credentials", func(t *testing.T) {
		stubAmbientAWSCredentials(t, false)
		assert.False(t, CredentialsAvailable(t.Context(), &planfile.StoreOptions{Type: planfile.S3StoreType}, false))
	})

	identities := &schema.AtmosConfiguration{}
	identities.Auth.Identities = map[string]schema.Identity{
		"aws-deploy": {Kind: "aws/permission-set"},
		"azure-plan": {Kind: "azure/subscription"},
	}
	resolver := &stubResolver{}

	t.Run("AWS identity with a resolver does not require ambient AWS credentials", func(t *testing.T) {
		stubAmbientAWSCredentials(t, false)
		opts := &planfile.StoreOptions{Type: planfile.S3StoreType, Identity: "aws-deploy", AtmosConfig: identities, Resolver: resolver}
		assert.True(t, CredentialsAvailable(t.Context(), opts, false))
	})

	t.Run("AWS identity does not fall back to ambient credentials", func(t *testing.T) {
		// An attached identity is what the backend uses, so ambient credentials
		// neither satisfy nor replace it.
		stubAmbientAWSCredentials(t, true)
		for name, opts := range map[string]*planfile.StoreOptions{
			"non-AWS identity":    {Type: planfile.S3StoreType, Identity: "azure-plan", AtmosConfig: identities, Resolver: resolver},
			"undefined identity":  {Type: planfile.S3StoreType, Identity: "missing", AtmosConfig: identities, Resolver: resolver},
			"no resolver":         {Type: planfile.S3StoreType, Identity: "aws-deploy", AtmosConfig: identities},
			"no Atmos configured": {Type: planfile.S3StoreType, Identity: "aws-deploy", Resolver: resolver},
		} {
			assert.False(t, CredentialsAvailable(t.Context(), opts, false), name)
		}
	})

	t.Run("local store needs no credentials", func(t *testing.T) {
		assert.True(t, CredentialsAvailable(t.Context(), &planfile.StoreOptions{Type: planfile.LocalStoreType}, true))
	})
}

func TestCheckPriorityAvailability(t *testing.T) {
	stubAmbientAWSCredentials(t, false)
	s3 := &planfile.StoreOptions{Type: planfile.S3StoreType}

	t.Run("priority candidate without credentials is rejected", func(t *testing.T) {
		err := CheckPriorityAvailability(planfile.StoreSourcePriority, s3, false)
		require.ErrorIs(t, err, errUtils.ErrPlanfileStoreUnavailable)
	})

	// Explicit selections are used as-is so a missing credential surfaces as an
	// error from the backend instead of a silent switch to another store.
	for _, source := range []planfile.StoreSource{
		planfile.StoreSourceExplicit, planfile.StoreSourceDefault, planfile.StoreSourceOnlyStore,
		planfile.StoreSourceEnvironment, planfile.StoreSourceFallback,
	} {
		t.Run(string(source)+" candidate is not checked", func(t *testing.T) {
			require.NoError(t, CheckPriorityAvailability(source, s3, false))
		})
	}

	t.Run("decorator applies the check", func(t *testing.T) {
		require.ErrorIs(t, AvailabilityDecorator(false)(planfile.StoreSourcePriority, s3), errUtils.ErrPlanfileStoreUnavailable)
		require.NoError(t, AvailabilityDecorator(false)(planfile.StoreSourceDefault, s3))
	})
}

func TestValidateStoreIdentities(t *testing.T) {
	config := func(identity string) *schema.AtmosConfiguration {
		cfg := &schema.AtmosConfiguration{}
		cfg.Auth.Identities = map[string]schema.Identity{"aws-deploy": {Kind: "aws/permission-set"}}
		cfg.Components.Terraform.Planfiles.Stores = map[string]schema.PlanfileStoreSpec{
			"s3":    {Type: planfile.S3StoreType, Identity: identity},
			"local": {Type: planfile.LocalStoreType},
		}
		return cfg
	}

	require.NoError(t, ValidateStoreIdentities(nil))
	require.NoError(t, ValidateStoreIdentities(config("")))
	require.NoError(t, ValidateStoreIdentities(config("aws-deploy")))

	err := ValidateStoreIdentities(config("typo"))
	require.ErrorIs(t, err, errUtils.ErrIdentityNotInConfig)
	assert.Contains(t, err.Error(), `"s3"`)
	assert.Contains(t, err.Error(), `"typo"`)
}
