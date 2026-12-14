package validation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests rely on.
var (
	_ = schema.Cluster{Name: "", ResourceGroup: "", Region: ""}
	_ = schema.Identity{Kind: "", Via: &schema.IdentityVia{Provider: ""}}
)

const testRoleARN = "arn:aws:iam::123456789012:role/Deploy"

func ssoProvider() schema.Provider {
	return schema.Provider{Kind: "aws/iam-identity-center", Region: "us-east-1", StartURL: "https://example.awsapps.com/start"}
}

func samlProvider() schema.Provider {
	return schema.Provider{Kind: "aws/saml", Region: "us-east-1", URL: "https://idp.example.com/saml"}
}

// TestValidateAuthConfig_IdentityRequiresVia covers identities that need an upstream provider or
// identity: without a via they cannot log in, so validation reports them up front. Standalone
// kinds keep authenticating on their own.
func TestValidateAuthConfig_IdentityRequiresVia(t *testing.T) {
	tests := []struct {
		name     string
		identity schema.Identity
		wantErr  error
	}{
		{name: "assume-role without via", identity: schema.Identity{Kind: "aws/assume-role", Principal: map[string]any{"assume_role": testRoleARN}}, wantErr: errUtils.ErrInvalidIdentityConfig},
		{name: "permission-set without via", identity: schema.Identity{Kind: "aws/permission-set", Principal: map[string]any{"name": "Dev", "account": map[string]any{"name": "dev"}}}, wantErr: errUtils.ErrInvalidIdentityConfig},
		{name: "assume-role with via", identity: schema.Identity{Kind: "aws/assume-role", Via: &schema.IdentityVia{Provider: "sso"}, Principal: map[string]any{"assume_role": testRoleARN}}},
		{name: "aws/user without via", identity: schema.Identity{Kind: "aws/user"}},
		{name: "aws/ambient without via", identity: schema.Identity{Kind: "aws/ambient"}},
		{name: "ambient without via", identity: schema.Identity{Kind: "ambient"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &schema.AuthConfig{
				Providers:  map[string]schema.Provider{"sso": ssoProvider()},
				Identities: map[string]schema.Identity{"target": tt.identity},
			}
			err := NewValidator().ValidateAuthConfig(cfg)
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
		})
	}
}

// TestValidateAuthConfig_SAMLProviderRequiresAssumeRole covers the aws/saml provider, which
// selects the role from the SAML assertion through the next identity's principal.assume_role.
func TestValidateAuthConfig_SAMLProviderRequiresAssumeRole(t *testing.T) {
	permissionSet := schema.Identity{Kind: "aws/permission-set", Via: &schema.IdentityVia{Provider: "saml"}, Principal: map[string]any{"name": "Dev", "account": map[string]any{"name": "dev"}}}
	assumeRole := schema.Identity{Kind: "aws/assume-role", Via: &schema.IdentityVia{Provider: "saml"}, Principal: map[string]any{"assume_role": testRoleARN}}

	t.Run("permission-set directly on aws/saml is rejected", func(t *testing.T) {
		cfg := &schema.AuthConfig{
			Providers:  map[string]schema.Provider{"saml": samlProvider()},
			Identities: map[string]schema.Identity{"dev": permissionSet},
		}
		err := NewValidator().ValidateAuthConfig(cfg)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidIdentityConfig)
	})

	t.Run("assume-role on aws/saml is accepted", func(t *testing.T) {
		cfg := &schema.AuthConfig{
			Providers:  map[string]schema.Provider{"saml": samlProvider()},
			Identities: map[string]schema.Identity{"deploy": assumeRole},
		}
		require.NoError(t, NewValidator().ValidateAuthConfig(cfg))
	})

	t.Run("identity chained after the assume-role is accepted", func(t *testing.T) {
		chained := schema.Identity{Kind: "aws/assume-role", Via: &schema.IdentityVia{Identity: "deploy"}, Principal: map[string]any{"assume_role": testRoleARN}}
		cfg := &schema.AuthConfig{
			Providers:  map[string]schema.Provider{"saml": samlProvider()},
			Identities: map[string]schema.Identity{"deploy": assumeRole, "admin": chained},
		}
		require.NoError(t, NewValidator().ValidateAuthConfig(cfg))
	})

	t.Run("aws/user with explicit via.provider on aws/saml is rejected", func(t *testing.T) {
		user := schema.Identity{Kind: "aws/user", Via: &schema.IdentityVia{Provider: "saml"}}
		cfg := &schema.AuthConfig{
			Providers:  map[string]schema.Provider{"saml": samlProvider()},
			Identities: map[string]schema.Identity{"me": user},
		}
		err := NewValidator().ValidateAuthConfig(cfg)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrInvalidIdentityConfig)
	})

	t.Run("permission-set on another provider is accepted", func(t *testing.T) {
		ps := permissionSet
		ps.Via = &schema.IdentityVia{Provider: "sso"}
		cfg := &schema.AuthConfig{
			Providers:  map[string]schema.Provider{"sso": ssoProvider()},
			Identities: map[string]schema.Identity{"dev": ps},
		}
		require.NoError(t, NewValidator().ValidateAuthConfig(cfg))
	})
}

// TestValidateAuthConfig_Integrations covers integration validation: each kind's required spec
// fields are checked the same way they are when the integration runs.
func TestValidateAuthConfig_Integrations(t *testing.T) {
	via := &schema.IntegrationVia{Identity: "dev"}
	tests := []struct {
		name        string
		integration schema.Integration
		wantErr     error
	}{
		{name: "azure/aks without resource_group", integration: schema.Integration{Kind: "azure/aks", Via: via, Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{Name: "aks-dev"}}}, wantErr: errUtils.ErrIntegrationFailed},
		{name: "azure/aks without cluster", integration: schema.Integration{Kind: "azure/aks", Via: via}, wantErr: errUtils.ErrIntegrationFailed},
		{name: "aws/eks without region", integration: schema.Integration{Kind: "aws/eks", Via: via, Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{Name: "eks-dev"}}}, wantErr: errUtils.ErrIntegrationFailed},
		{name: "unknown kind", integration: schema.Integration{Kind: "aws/unknown", Via: via}, wantErr: errUtils.ErrUnknownIntegrationKind},
		{name: "missing kind", integration: schema.Integration{Via: via}, wantErr: errUtils.ErrUnknownIntegrationKind},
		{name: "complete azure/aks", integration: schema.Integration{Kind: "azure/aks", Via: via, Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{Name: "aks-dev", ResourceGroup: "rg-aks"}}}},
		{name: "complete aws/eks", integration: schema.Integration{Kind: "aws/eks", Via: via, Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{Name: "eks-dev", Region: "us-east-1"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &schema.AuthConfig{Integrations: map[string]schema.Integration{"dev/cluster": tt.integration}}
			err := NewValidator().ValidateAuthConfig(cfg)
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
			assert.Contains(t, err.Error(), "dev/cluster")
		})
	}
}
