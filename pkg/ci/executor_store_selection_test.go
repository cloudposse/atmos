package ci

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

var _ = schema.PlanfilesConfig{Default: "", Priority: nil, Stores: nil}

// TestCreatePlanfileStore_ConfiguredSelection verifies that native CI reads from
// the configured destination even when GitHub Actions auto-detection is active.
func TestCreatePlanfileStore_ConfiguredSelection(t *testing.T) {
	for _, tc := range []struct {
		name         string
		defaultStore string
		priority     []string
		wantStore    string
		wantError    error
	}{
		{name: "priority overrides environment", priority: []string{"primary"}, wantStore: "primary"},
		{name: "priority preserves order", priority: []string{"secondary", "primary"}, wantStore: "secondary"},
		{name: "unconfigured priority entry is skipped", priority: []string{"missing", "primary"}, wantStore: "primary"},
		{name: "unavailable remote stores are skipped", priority: []string{"github", "s3", "primary"}, wantStore: "primary"},
		{name: "default overrides priority", defaultStore: "secondary", priority: []string{"primary"}, wantStore: "secondary"},
		{name: "missing default fails", defaultStore: "missing", priority: []string{"primary"}, wantError: errUtils.ErrArtifactStoreNotFound},
		{name: "exhausted priority fails", priority: []string{"missing"}, wantError: errUtils.ErrArtifactStoreNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", "true")
			t.Setenv("ATMOS_PLANFILE_BUCKET", "")
			for _, name := range []string{"ATMOS_CI_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI"} {
				t.Setenv(name, "")
			}
			t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
			config := &schema.AtmosConfiguration{}
			config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
				Default: tc.defaultStore, Priority: tc.priority,
				Stores: seededPlanfileStores(t),
			}
			config.Components.Terraform.Planfiles.Stores["github"] = schema.PlanfileStoreSpec{Type: "github/artifacts"}
			config.Components.Terraform.Planfiles.Stores["s3"] = schema.PlanfileStoreSpec{Type: "aws/s3", Options: map[string]any{"bucket": "unused", "region": "us-east-1"}}

			selected, err := createPlanfileStore(ExecuteOptions{AtmosConfig: config})
			if tc.wantError != nil {
				require.ErrorIs(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, selected)
			for _, name := range []string{"primary", "secondary"} {
				exists, err := selected.Exists(context.Background(), name)
				require.NoError(t, err)
				assert.Equal(t, name == tc.wantStore, exists, "artifact from %s", name)
			}
		})
	}
}

func seededPlanfileStores(t *testing.T) map[string]schema.PlanfileStoreSpec {
	t.Helper()
	stores := make(map[string]schema.PlanfileStoreSpec)
	for _, name := range []string{"primary", "secondary"} {
		spec := schema.PlanfileStoreSpec{
			Type: "local/dir", Options: map[string]any{"path": filepath.Join(t.TempDir(), name)},
		}
		backend, err := artifact.NewStore(artifact.StoreOptions{Type: spec.Type, Options: spec.Options})
		require.NoError(t, err)
		require.NoError(t, backend.Upload(context.Background(), name, []artifact.FileEntry{
			{Name: "plan.tfplan", Data: strings.NewReader(name), Size: int64(len(name))},
		}, nil))
		stores[name] = spec
	}
	return stores
}

func TestPlanfileCredentialAvailability(t *testing.T) {
	t.Run("GitHub token", func(t *testing.T) {
		t.Setenv("ATMOS_CI_GITHUB_TOKEN", "fixture-token")
		checker := planfileEnvironmentChecker{options: artifact.StoreOptions{Type: "github/artifacts"}}
		assert.True(t, checker.IsAvailable(t.Context()))
	})
	t.Run("AWS default credential chain", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "fixture-access-key")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-secret-key")
		t.Setenv("AWS_PROFILE", "")
		t.Setenv("AWS_DEFAULT_PROFILE", "")
		t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
		checker := planfileEnvironmentChecker{options: artifact.StoreOptions{Type: "aws/s3"}}
		assert.True(t, checker.IsAvailable(t.Context()))
	})
	t.Run("Atmos identity does not require ambient AWS credentials", func(t *testing.T) {
		t.Setenv("AWS_PROFILE", "not-an-ambient-profile")
		config := &schema.AtmosConfiguration{}
		config.Auth.Identities = map[string]schema.Identity{"deployment": {Kind: "aws/assume-role"}}
		checker := planfileEnvironmentChecker{options: artifact.StoreOptions{
			Type: "aws/s3", Identity: "deployment", AtmosConfig: config, Resolver: &capturingPlanfileResolver{},
		}}
		assert.True(t, checker.IsAvailable(t.Context()))
	})
}

// TestCreatePlanfileStore_PriorityIdentity preserves per-store authentication during priority selection.
func TestCreatePlanfileStore_PriorityIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, identity, componentIdentity string
		wantError                         error
	}{
		{name: "store overrides component", identity: "aws-backend", componentIdentity: "azure-plan"},
		{name: "store without component identity", identity: "aws-backend"},
		{name: "unknown store identity", identity: "typo", wantError: errUtils.ErrIdentityNotInConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &capturingPlanfileResolver{}
			original := defaultResolverFactory
			defaultResolverFactory = func(_ authtypes.AuthManager, _ *schema.ConfigAndStacksInfo) store.AuthContextResolver {
				return resolver
			}
			t.Cleanup(func() { defaultResolverFactory = original })
			config := &schema.AtmosConfiguration{}
			config.Auth.Identities = map[string]schema.Identity{
				"aws-backend": {Kind: "aws/permission-set"},
				"azure-plan":  {Kind: "azure/subscription"},
			}
			config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
				Priority: []string{"s3", "local"},
				Stores: map[string]schema.PlanfileStoreSpec{
					"s3":    {Type: "aws/s3", Identity: tc.identity, Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
					"local": {Type: "local/dir", Options: map[string]any{"path": t.TempDir()}},
				},
			}
			selected, err := createPlanfileStore(ExecuteOptions{
				AtmosConfig: config,
				Info:        &schema.ConfigAndStacksInfo{Identity: tc.componentIdentity, AuthManager: &planfileIdentityStubAuthManager{}},
			})
			if tc.wantError != nil {
				require.ErrorIs(t, err, tc.wantError)
				assert.Nil(t, selected)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "aws/s3", selected.Name())
			// The resolver stops before a network request and records the effective identity.
			_, err = selected.Exists(t.Context(), "plan")
			require.Error(t, err)
			assert.Equal(t, tc.identity, resolver.gotIdentity)
		})
	}
}

// TestCreatePlanfileStore_NonAWSComponentIdentity verifies that a component identity
// which cannot produce AWS credentials does not make an S3 priority entry look
// available. It would be selected and then fail on its first request, blocking the
// local fallback.
func TestCreatePlanfileStore_NonAWSComponentIdentity(t *testing.T) {
	original := defaultResolverFactory
	defaultResolverFactory = func(_ authtypes.AuthManager, _ *schema.ConfigAndStacksInfo) store.AuthContextResolver {
		return &capturingPlanfileResolver{}
	}
	t.Cleanup(func() { defaultResolverFactory = original })

	config := &schema.AtmosConfiguration{}
	config.Auth.Identities = map[string]schema.Identity{
		"aws-plan":   {Kind: "aws/assume-role"},
		"azure-plan": {Kind: "azure/subscription"},
	}
	config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
		Priority: []string{"s3", "local"},
		Stores: map[string]schema.PlanfileStoreSpec{
			"s3":    {Type: "aws/s3", Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
			"local": {Type: "local/dir", Options: map[string]any{"path": t.TempDir()}},
		},
	}

	for _, tc := range []struct{ identity, want string }{
		{identity: "azure-plan", want: "local/dir"},
		// Negative path: an AWS component identity still selects S3.
		{identity: "aws-plan", want: "aws/s3"},
	} {
		t.Run(tc.identity, func(t *testing.T) {
			selected, err := createPlanfileStore(ExecuteOptions{
				AtmosConfig: config,
				Info:        &schema.ConfigAndStacksInfo{Identity: tc.identity, AuthManager: &planfileIdentityStubAuthManager{}},
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, selected.Name())
		})
	}
}

func TestPlanfileCredentialAvailability_Identity(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Auth.Identities = map[string]schema.Identity{
		"aws-deploy": {Kind: "aws/permission-set"},
		"azure-plan": {Kind: "azure/subscription"},
	}
	resolver := &capturingPlanfileResolver{}

	// An attached identity is what the backend uses, so it alone decides availability.
	for name, tc := range map[string]struct {
		opts artifact.StoreOptions
		want bool
	}{
		"AWS identity with a resolver": {artifact.StoreOptions{Type: "aws/s3", Identity: "aws-deploy", AtmosConfig: config, Resolver: resolver}, true},
		"non-AWS identity":             {artifact.StoreOptions{Type: "aws/s3", Identity: "azure-plan", AtmosConfig: config, Resolver: resolver}, false},
		"undefined identity":           {artifact.StoreOptions{Type: "aws/s3", Identity: "missing", AtmosConfig: config, Resolver: resolver}, false},
		"no resolver":                  {artifact.StoreOptions{Type: "aws/s3", Identity: "aws-deploy", AtmosConfig: config}, false},
		"no Atmos configuration":       {artifact.StoreOptions{Type: "aws/s3", Identity: "aws-deploy", Resolver: resolver}, false},
	} {
		t.Run(name, func(t *testing.T) {
			checker := planfileEnvironmentChecker{options: tc.opts}
			assert.Equal(t, tc.want, checker.IsAvailable(t.Context()))
		})
	}
}

// TestCreatePlanfileStore_UsesSharedSelection verifies the CI hooks select through
// SelectPlanfileStore, the selection the `atmos terraform planfile` commands also
// use, so both pick the same store (see TestSelectStore_MatchesCIHookSelection in
// cmd/terraform/planfile).
func TestCreatePlanfileStore_UsesSharedSelection(t *testing.T) {
	for _, tc := range []struct {
		event         string
		requireUpload bool
	}{
		{event: "after.terraform.plan", requireUpload: true},
		{event: "before.terraform.apply"},
		{event: "before.terraform.deploy"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			// With a token but no Actions runtime API, uploads skip GitHub while reads use it.
			for _, name := range []string{"ATMOS_CI_GITHUB_TOKEN", "GH_TOKEN", "ACTIONS_RUNTIME_TOKEN", "ACTIONS_RESULTS_URL", "ATMOS_PLANFILE_BUCKET"} {
				t.Setenv(name, "")
			}
			t.Setenv("GITHUB_TOKEN", "fixture-token")
			config := &schema.AtmosConfiguration{}
			config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
				Priority: []string{"github", "primary"},
				Stores:   seededPlanfileStores(t),
			}
			config.Components.Terraform.Planfiles.Stores["github"] = schema.PlanfileStoreSpec{
				Type: "github/artifacts", Options: map[string]any{"owner": "example", "repo": "repo"},
			}

			hook, err := createPlanfileStore(ExecuteOptions{AtmosConfig: config, Event: tc.event})
			require.NoError(t, err)
			shared, err := SelectPlanfileStore(config, WithPlanfileUpload(tc.requireUpload))
			require.NoError(t, err)

			assert.Equal(t, shared.Store.Name(), hook.Name())
			want := "github/artifacts"
			if tc.requireUpload {
				want = "local/dir"
			}
			assert.Equal(t, want, hook.Name())
		})
	}
}

func TestSelectPlanfileStore_ExplicitStore(t *testing.T) {
	t.Setenv("ATMOS_PLANFILE_BUCKET", "env-bucket")
	t.Setenv("GITHUB_ACTIONS", "true")
	config := &schema.AtmosConfiguration{}
	config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
		Default: "primary",
		Stores:  seededPlanfileStores(t),
	}

	t.Run("configured name overrides default and environment", func(t *testing.T) {
		selected, err := SelectPlanfileStore(config, WithPlanfileStoreName("secondary"))
		require.NoError(t, err)
		exists, err := selected.Store.Exists(context.Background(), "secondary")
		require.NoError(t, err)
		assert.True(t, exists, "the secondary store must be selected")
	})

	t.Run("store type is used directly", func(t *testing.T) {
		t.Chdir(t.TempDir())
		selected, err := SelectPlanfileStore(config, WithPlanfileStoreName("local/dir"))
		require.NoError(t, err)
		assert.Equal(t, "local/dir", selected.Options.Type)
		assert.Empty(t, selected.Options.Options)
	})

	t.Run("selected options do not alias the configuration", func(t *testing.T) {
		selected, err := SelectPlanfileStore(config)
		require.NoError(t, err)
		want := config.Components.Terraform.Planfiles.Stores["primary"].Options["path"]
		selected.Options.Options["path"] = "changed"
		assert.Equal(t, want, config.Components.Terraform.Planfiles.Stores["primary"].Options["path"])
	})
}

// TestCreatePlanfileStore_StoreIdentityWithoutComponentAuth verifies that a store's
// own identity is authenticated when the component run has no auth manager. The CI
// hooks pass an auth manager factory; without it the S3 entry has no resolver, is
// treated as unavailable, and the plan would go to the local fallback instead.
func TestCreatePlanfileStore_StoreIdentityWithoutComponentAuth(t *testing.T) {
	errFactory := errors.New("factory failed")

	for _, tc := range []struct {
		name          string
		info          *schema.ConfigAndStacksInfo
		storeIdentity string
		noFactory     bool
		factoryErr    error
		wantStore     string
		wantFactory   int
		wantError     error
	}{
		{name: "no component info", storeIdentity: "aws-backend", wantStore: "aws/s3", wantFactory: 1},
		{name: "component identity without auth manager", info: &schema.ConfigAndStacksInfo{Identity: "azure-plan"}, storeIdentity: "aws-backend", wantStore: "aws/s3", wantFactory: 1},
		{name: "component auth manager is reused", info: &schema.ConfigAndStacksInfo{AuthManager: &planfileIdentityStubAuthManager{}}, storeIdentity: "aws-backend", wantStore: "aws/s3"},
		{name: "no store identity", wantStore: "local/dir"},
		{name: "no factory", storeIdentity: "aws-backend", noFactory: true, wantStore: "local/dir"},
		{name: "factory error", storeIdentity: "aws-backend", factoryErr: errFactory, wantFactory: 1, wantError: errUtils.ErrFailedToInitializeAuthManager},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &capturingPlanfileResolver{}
			original := defaultResolverFactory
			defaultResolverFactory = func(_ authtypes.AuthManager, _ *schema.ConfigAndStacksInfo) store.AuthContextResolver {
				return resolver
			}
			t.Cleanup(func() { defaultResolverFactory = original })

			config := &schema.AtmosConfiguration{}
			config.Auth.Identities = map[string]schema.Identity{
				"aws-backend": {Kind: "aws/permission-set"},
				"azure-plan":  {Kind: "azure/subscription"},
			}
			config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
				Priority: []string{"s3", "local"},
				Stores: map[string]schema.PlanfileStoreSpec{
					"s3":    {Type: "aws/s3", Identity: tc.storeIdentity, Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
					"local": {Type: "local/dir", Options: map[string]any{"path": t.TempDir()}},
				},
			}

			factoryCalls := 0
			opts := ExecuteOptions{Event: "after.terraform.plan", AtmosConfig: config, Info: tc.info}
			if !tc.noFactory {
				opts.PlanfileAuthManagerFactory = func(*schema.AtmosConfiguration) (authtypes.AuthManager, error) {
					factoryCalls++
					if tc.factoryErr != nil {
						return nil, tc.factoryErr
					}
					return &planfileIdentityStubAuthManager{}, nil
				}
			}

			selected, err := createPlanfileStore(opts)
			assert.Equal(t, tc.wantFactory, factoryCalls)
			if tc.wantError != nil {
				require.ErrorIs(t, err, tc.wantError)
				require.ErrorIs(t, err, errFactory)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantStore, selected.Name())
			if tc.info != nil && tc.wantFactory > 0 {
				assert.Nil(t, tc.info.AuthManager, "the caller's info must not be changed")
			}
			if tc.wantStore == "aws/s3" {
				// The resolver stops before a network request and records the store identity.
				_, err = selected.Exists(t.Context(), "plan")
				require.Error(t, err)
				assert.Equal(t, tc.storeIdentity, resolver.gotIdentity)
			}
		})
	}
}

// TestCreatePlanfileStore_DisabledComponentIdentity verifies that a component run
// with auth disabled (`--identity=false`) selects a `priority` S3 store from ambient
// credentials, as the `atmos terraform planfile` commands do. Recording the disabled
// value as the store identity made CI skip S3 and upload to the local fallback.
func TestCreatePlanfileStore_DisabledComponentIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		info *schema.ConfigAndStacksInfo
	}{
		{name: "disabled identity value", info: &schema.ConfigAndStacksInfo{Identity: identityDisabledValue}},
		{name: "unresolved selection value", info: &schema.ConfigAndStacksInfo{Identity: identitySelectValue}},
		{name: "auth disabled", info: &schema.ConfigAndStacksInfo{Identity: "aws-backend", AuthDisabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AWS_ACCESS_KEY_ID", "fixture-access-key")
			t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-secret-key")
			t.Setenv("AWS_PROFILE", "")
			t.Setenv("AWS_DEFAULT_PROFILE", "")
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))

			config := &schema.AtmosConfiguration{}
			config.Auth.Identities = map[string]schema.Identity{"aws-backend": {Kind: "aws/permission-set"}}
			config.Components.Terraform.Planfiles = schema.PlanfilesConfig{
				Priority: []string{"s3", "local"},
				Stores: map[string]schema.PlanfileStoreSpec{
					"s3":    {Type: "aws/s3", Options: map[string]any{"bucket": "plans", "region": "us-east-1"}},
					"local": {Type: "local/dir", Options: map[string]any{"path": t.TempDir()}},
				},
			}

			selected, err := SelectPlanfileStore(config, WithPlanfileStoreInfo(tc.info), WithPlanfileUpload(true))
			require.NoError(t, err)
			assert.Equal(t, "aws/s3", selected.Options.Type)
			assert.Empty(t, selected.Options.Identity, "the store must use the default credential chain")

			// The CLI, which has no component identity, selects the same store.
			cli, err := SelectPlanfileStore(config, WithPlanfileUpload(true))
			require.NoError(t, err)
			assert.Equal(t, selected.Options.Type, cli.Options.Type)
		})
	}

	t.Run("a store's own identity still applies", func(t *testing.T) {
		assert.Empty(t, componentStoreIdentity(&schema.ConfigAndStacksInfo{Identity: identityDisabledValue}))
		assert.Equal(t, "azure-plan", componentStoreIdentity(&schema.ConfigAndStacksInfo{Identity: "azure-plan"}))
		opts := artifact.StoreOptions{}
		attachStoreIdentity(&opts, &schema.ConfigAndStacksInfo{Identity: identityDisabledValue}, "aws-backend")
		assert.Equal(t, "aws-backend", opts.Identity)
	})
}

// TestPlanfileCredentialAvailability_GenericAmbientIdentity verifies that a generic `ambient`
// identity, which passes the runner's environment through, is available for an `aws/s3` store
// when the default AWS credential chain resolves, and unavailable when it does not.
func TestPlanfileCredentialAvailability_GenericAmbientIdentity(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Auth.Identities = map[string]schema.Identity{"runner": {Kind: "ambient"}}
	isolateAWSEnv := func(t *testing.T) {
		t.Helper()
		for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI"} {
			t.Setenv(name, "")
		}
		t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
		t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	}
	newChecker := func(resolver artifact.AuthContextResolver) planfileEnvironmentChecker {
		return planfileEnvironmentChecker{options: artifact.StoreOptions{
			Type: "aws/s3", Identity: "runner", AtmosConfig: config, Resolver: resolver,
		}}
	}

	t.Run("ambient AWS credentials available", func(t *testing.T) {
		isolateAWSEnv(t)
		t.Setenv("AWS_ACCESS_KEY_ID", "fixture-access-key")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-secret-key")
		assert.True(t, newChecker(&capturingPlanfileResolver{}).IsAvailable(t.Context()))
	})

	t.Run("no ambient AWS credentials", func(t *testing.T) {
		isolateAWSEnv(t)
		assert.False(t, newChecker(&capturingPlanfileResolver{}).IsAvailable(t.Context()))
	})

	t.Run("no resolver", func(t *testing.T) {
		isolateAWSEnv(t)
		t.Setenv("AWS_ACCESS_KEY_ID", "fixture-access-key")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture-secret-key")
		assert.False(t, newChecker(nil).IsAvailable(t.Context()))
	})
}

// TestUseDefaultCredentialChain verifies that only a generic `ambient` identity on an S3 store is
// dropped, so the backend uses the default AWS credential chain, while explicit AWS identities keep
// their resolver.
func TestUseDefaultCredentialChain(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Auth.Identities = map[string]schema.Identity{
		"runner": {Kind: "ambient"},
		"admin":  {Kind: "aws/permission-set"},
	}
	resolver := &capturingPlanfileResolver{}

	tests := []struct {
		name         string
		storeType    string
		identity     string
		wantIdentity string
		wantResolver bool
	}{
		{name: "generic ambient on s3", storeType: "aws/s3", identity: "runner"},
		{name: "aws identity on s3", storeType: "aws/s3", identity: "admin", wantIdentity: "admin", wantResolver: true},
		{name: "generic ambient on another store", storeType: "azure/blob", identity: "runner", wantIdentity: "runner", wantResolver: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := artifact.StoreOptions{Type: tc.storeType, Identity: tc.identity, AtmosConfig: config, Resolver: resolver}
			useDefaultCredentialChain(&opts)
			assert.Equal(t, tc.wantIdentity, opts.Identity)
			assert.Equal(t, tc.wantResolver, opts.Resolver != nil)
		})
	}
}
