package auth

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

var _ = schema.Identity{Kind: "aws/assume-role", Required: true, Credentials: map[string]any{"delivery": "env"}}

func TestCheckRequiredIdentityDelivery(t *testing.T) {
	env := map[string]any{"delivery": "env"}
	profile := map[string]any{"delivery": "profile"}
	tests := []struct {
		name       string
		primary    string
		identities map[string]schema.Identity
		wantErr    bool
	}{
		{
			name:    "env primary with profile required secondary",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "aws/assume-role", Credentials: env},
				"network": {Kind: "aws/assume-role", Required: true},
			},
			wantErr: true,
		},
		{
			name:    "env primary resolved case-insensitively",
			primary: "DEPLOY",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "aws/assume-role", Credentials: env},
				"network": {Kind: "aws/assume-role", Required: true},
			},
			wantErr: true,
		},
		{
			name:    "profile primary with env required secondary",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "aws/assume-role"},
				"network": {Kind: "aws/assume-role", Required: true, Credentials: env},
			},
			wantErr: true,
		},
		{
			name:    "env primary that is itself required and alone",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":   {Kind: "aws/assume-role", Required: true, Credentials: env},
				"optional": {Kind: "aws/assume-role"},
			},
		},
		{
			name:    "env primary without required identities",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy": {Kind: "aws/assume-role", Credentials: env},
			},
		},
		{
			name:    "profile primary with profile required secondaries",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "aws/assume-role", Credentials: profile},
				"network": {Kind: "aws/assume-role", Required: true},
				"shared":  {Kind: "aws/permission-set", Required: true, Credentials: profile},
			},
		},
		{
			name:    "non-AWS secondary with an env-like setting is ignored",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy": {Kind: "aws/assume-role"},
				"azure":  {Kind: "azure/subscription", Required: true, Credentials: env},
			},
		},
		{
			name:    "case-variant of the primary is skipped like additional authentication",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy": {Kind: "aws/assume-role", Credentials: env},
				"DEPLOY": {Kind: "aws/assume-role", Required: true},
			},
		},
		{
			// strings.EqualFold matches U+017F (long s) with "S"; the lookup must follow the manager,
			// which lowercases, so the env-delivered variant is never mistaken for the primary.
			name:    "Unicode fold variant is not resolved as the primary",
			primary: "OPS-S",
			identities: map[string]schema.Identity{
				"ops-s":      {Kind: "aws/assume-role"},
				"ops-\u017f": {Kind: "aws/assume-role", Credentials: env},
				"network":    {Kind: "aws/assume-role", Required: true},
			},
		},
		{
			name:    "a delivery setting on an identity without the capability is ignored",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "unknown/kind", Credentials: map[string]any{"delivery": "env"}},
				"network": {Kind: "aws/assume-role", Required: true},
			},
		},
		{
			name:    "invalid delivery is left to identity validation",
			primary: "deploy",
			identities: map[string]schema.Identity{
				"deploy":  {Kind: "aws/assume-role", Credentials: map[string]any{"delivery": "wrong"}},
				"network": {Kind: "aws/assume-role", Required: true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &stubAuthManager{identities: tt.identities}
			err := checkRequiredIdentityDelivery(mgr, tt.primary)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrEnvDeliveryWithRequiredIdentities)
			assert.NotEmpty(t, errUtils.AllHints(err))
		})
	}
}

func TestAuthenticateAndWriteEnv_RejectsEnvDeliveryWithRequiredBeforeAuthentication(t *testing.T) {
	mgr := &trackingAuthManager{stubAuthManager: stubAuthManager{
		whoami: &types.WhoamiInfo{Provider: "p", Identity: "deploy"},
		identities: map[string]schema.Identity{
			"deploy":  {Kind: "aws/assume-role", Credentials: map[string]any{"delivery": "env"}},
			"network": {Kind: "aws/assume-role", Required: true},
		},
	}}
	stack := &schema.ConfigAndStacksInfo{}

	err := authenticateAndWriteEnv(context.Background(), mgr, "deploy", &schema.AtmosConfiguration{}, stack)

	require.ErrorIs(t, err, errUtils.ErrEnvDeliveryWithRequiredIdentities)
	assert.Empty(t, mgr.authenticatedIdentities, "no identity may authenticate when the combination is rejected")
	assert.Nil(t, stack.SanitizedEnv)
}

func TestAuthenticateAndWriteEnv_ProfileRequiredIdentitiesStillAuthenticate(t *testing.T) {
	mgr := &trackingAuthManager{stubAuthManager: stubAuthManager{
		whoami: &types.WhoamiInfo{Provider: "p", Identity: "deploy"},
		identities: map[string]schema.Identity{
			"deploy":  {Kind: "aws/assume-role"},
			"network": {Kind: "aws/assume-role", Required: true},
		},
	}}

	err := authenticateAndWriteEnv(context.Background(), mgr, "deploy", &schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{})

	require.NoError(t, err)
	assert.Equal(t, []string{"deploy", "network"}, mgr.authenticatedIdentities)
}
