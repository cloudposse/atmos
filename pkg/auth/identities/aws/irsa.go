package aws

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// irsaIdentity exchanges the projected ServiceAccount token with STS. The
// existing assume-role implementation manages the resulting AWS profile.
type irsaIdentity struct{ *assumeRoleIdentity }

func NewIRSAIdentity(name string, cfg *schema.Identity) (types.Identity, error) {
	if cfg == nil || cfg.Kind != types.IdentityKindAWSIRSA || name == "" || cfg.Via != nil {
		return nil, fmt.Errorf("%w: aws/irsa requires a named standalone identity", errUtils.ErrInvalidIdentityConfig)
	}
	return &irsaIdentity{&assumeRoleIdentity{name: name, config: cfg, rootProviderName: name}}, nil
}

func (i *irsaIdentity) Kind() string                     { return types.IdentityKindAWSIRSA }
func (i *irsaIdentity) IsStandalone() bool               { return true }
func (i *irsaIdentity) PersistsCredentials() bool        { return false }
func (i *irsaIdentity) GetProviderName() (string, error) { return i.name, nil }
func (i *irsaIdentity) setting(key, env string) string {
	if v, ok := i.config.Principal[key].(string); ok && v != "" {
		return v
	}
	settings := viper.New()
	settings.AutomaticEnv()
	return settings.GetString(env)
}

func (i *irsaIdentity) Validate() error {
	if i.setting("assume_role", "AWS_ROLE_ARN") == "" || i.setting("token_file", "AWS_WEB_IDENTITY_TOKEN_FILE") == "" {
		return fmt.Errorf("%w: aws/irsa requires a role ARN and a projected token file", errUtils.ErrInvalidIdentityConfig)
	}
	return nil
}

func (i *irsaIdentity) Authenticate(ctx context.Context, _ types.ICredentials) (types.ICredentials, error) {
	if err := i.Validate(); err != nil {
		return nil, err
	}
	token, err := os.ReadFile(i.setting("token_file", "AWS_WEB_IDENTITY_TOKEN_FILE"))
	if err != nil {
		return nil, fmt.Errorf("%w: read projected service account token: %w", errUtils.ErrAuthenticationFailed, err)
	}
	tokenText := strings.TrimSpace(string(token))
	if tokenText == "" {
		return nil, fmt.Errorf("%w: empty projected service account token", errUtils.ErrAuthenticationFailed)
	}
	if audience, ok := i.config.Principal["audience"]; ok {
		expected, valid := audience.(string)
		var claims jwt.RegisteredClaims
		// This is an additional local audience constraint. STS verifies the signature
		// and applies the identity provider and IAM role trust policies.
		_, _, parseErr := jwt.NewParser().ParseUnverified(tokenText, &claims)
		if !valid || expected == "" || parseErr != nil || !slices.Contains(claims.Audience, expected) {
			return nil, fmt.Errorf("%w: projected token does not match the configured audience", errUtils.ErrAuthenticationFailed)
		}
	}
	// Use the unsigned web-identity exchange directly, even when unrelated AWS
	// environment variables or an instance profile are available.
	role := *i.assumeRoleIdentity
	role.roleArn = i.setting("assume_role", "AWS_ROLE_ARN")
	role.region = i.setting("region", "AWS_REGION")
	return role.assumeRoleWithWebIdentity(ctx, &types.OIDCCredentials{Token: tokenText})
}

func (i *irsaIdentity) AuthenticateStandalone(ctx context.Context) (types.ICredentials, error) {
	return i.Authenticate(ctx, nil)
}

// A cache lookup must not contact STS or report credentials before the manager
// has materialized the subprocess profile. Authenticate reads the current token.
func (i *irsaIdentity) LoadCredentials(context.Context) (types.ICredentials, error) {
	return nil, errUtils.ErrNoCredentialsFound
}
