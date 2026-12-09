package types

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
)

// OIDCCredentials defines OIDC-specific credential fields.
type OIDCCredentials struct {
	Token    string `json:"token,omitempty"`
	Provider string `json:"provider,omitempty"`
	Audience string `json:"audience,omitempty"`
}

// IsExpired implements ICredentials for OIDCCredentials.
//
// Expiration contract:
//   - A decodable JWT with an `exp` claim is expired once `exp` (minus a 5-minute
//     skew) has passed.
//   - A token with no derivable expiration (no `exp` claim, or not a JWT at all) is
//     treated as non-expiring, matching the AWS/Azure/GCP credential types.
//   - A malformed JWT (a payload that fails base64 or JSON decoding) fails closed and
//     is treated as expired, so the OIDC token is re-fetched instead of being reused.
func (c *OIDCCredentials) IsExpired() bool {
	exp, err := c.GetExpiration()
	if err != nil {
		// Malformed token: fail closed so the token is re-fetched rather than reused.
		return true
	}
	if exp == nil {
		// No derivable expiration: treat as non-expiring (consistent with AWS/Azure/GCP).
		return false
	}
	// 5m skew to avoid edge expirations.
	return time.Now().After(exp.Add(-5 * time.Minute))
}

// GetExpiration implements ICredentials for OIDCCredentials.
func (c *OIDCCredentials) GetExpiration() (*time.Time, error) {
	// Expect c.Token to be a JWT. Decode payload and extract "exp" (seconds since epoch).
	parts := strings.Split(c.Token, ".")
	if len(parts) < 2 {
		return nil, nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.Join(errUtils.ErrAuthOidcDecodeFailed, err)
	}
	// A JWT NumericDate may be written as an integer or a floating-point number (4102444800 or
	// 4102444800.0); both mean the same second, and fractional seconds are dropped.
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.Join(errUtils.ErrAuthOidcUnmarshalFailed, err)
	}
	if claims.Exp < 1 || claims.Exp >= math.MaxInt64 {
		return nil, nil
	}
	// Convert to local timezone for display to user.
	t := time.Unix(int64(claims.Exp), 0).Local()
	return &t, nil
}

// BuildWhoamiInfo implements ICredentials for OIDCCredentials.
func (c *OIDCCredentials) BuildWhoamiInfo(info *WhoamiInfo) {
	if info == nil {
		return
	}
	// Typically, this is not used for OIDC credentials. As we just fetched the credentials from GitHub, they won't expire.
	if exp, _ := c.GetExpiration(); exp != nil {
		info.Expiration = exp
	}
}

// Validate is not implemented for OIDC credentials.
// OIDC tokens cannot be validated without provider-specific logic.
func (c *OIDCCredentials) Validate(ctx context.Context) (*ValidationInfo, error) {
	return nil, errUtils.ErrNotImplemented
}
