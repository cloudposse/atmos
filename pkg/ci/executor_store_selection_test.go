package ci

import (
	"context"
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
		// Unresolvable names are configuration errors rather than silently skipped entries.
		{name: "unconfigured priority entry fails", priority: []string{"missing", "primary"}, wantError: errUtils.ErrPlanfileStoreNotFound},
		{name: "unavailable remote stores are skipped", priority: []string{"github", "s3", "primary"}, wantStore: "primary"},
		{name: "default overrides priority", defaultStore: "secondary", priority: []string{"primary"}, wantStore: "secondary"},
		{name: "missing default fails", defaultStore: "missing", priority: []string{"primary"}, wantError: errUtils.ErrPlanfileStoreNotFound},
		{name: "exhausted priority fails", priority: []string{"github", "s3"}, wantError: errUtils.ErrPlanfileStoreUnavailable},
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
