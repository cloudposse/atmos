package types

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func jwtWithExp(t time.Time) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payloadStruct := struct {
		Exp int64 `json:"exp"`
	}{Exp: t.Unix()}
	raw, _ := json.Marshal(payloadStruct)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	// signature part is ignored by our parser; include a placeholder.
	return fmt.Sprintf("%s.%s.", header, payload)
}

func TestOIDCCredentials_GetExpiration(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	// No parts -> nil, nil.
	c := &OIDCCredentials{Token: "not-a-jwt"}
	exp, err := c.GetExpiration()
	assert.NoError(t, err)
	assert.Nil(t, exp)

	// Valid exp.
	c.Token = jwtWithExp(now.Add(42 * time.Minute))
	exp, err = c.GetExpiration()
	assert.NoError(t, err)
	if assert.NotNil(t, exp) {
		assert.WithinDuration(t, now.Add(42*time.Minute), *exp, time.Second)
	}

	// Bad base64 in payload -> decode error.
	c.Token = "aGVh.Zm9v+notbase64.sig"
	exp, err = c.GetExpiration()
	assert.Nil(t, exp)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrAuthOidcDecodeFailed))

	// Bad JSON in payload -> unmarshal error.
	header := base64.RawURLEncoding.EncodeToString([]byte("{}"))
	payload := base64.RawURLEncoding.EncodeToString([]byte("not-json"))
	c.Token = fmt.Sprintf("%s.%s.", header, payload)
	exp, err = c.GetExpiration()
	assert.Nil(t, exp)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrAuthOidcUnmarshalFailed))
}

func TestOIDCCredentials_IsExpired_WithSkew(t *testing.T) {
	// With 5m skew, a token expiring in <5m should be considered expired now.
	soon := time.Now().UTC().Add(4*time.Minute + 30*time.Second)
	far := time.Now().UTC().Add(10 * time.Minute)

	c1 := &OIDCCredentials{Token: jwtWithExp(soon)}
	assert.True(t, c1.IsExpired())

	c2 := &OIDCCredentials{Token: jwtWithExp(far)}
	assert.False(t, c2.IsExpired())

	// No exp claim (valid JSON payload without `exp`) -> not expired.
	emptyClaims := base64.RawURLEncoding.EncodeToString([]byte("{}"))
	c3 := &OIDCCredentials{Token: "header." + emptyClaims + ".sig"}
	assert.False(t, c3.IsExpired())

	// Malformed JWT (payload fails base64 decode) -> fail closed (expired).
	c4 := &OIDCCredentials{Token: "aGVh.Zm9v+notbase64.sig"}
	assert.True(t, c4.IsExpired())

	// Malformed JWT (payload is not valid JSON) -> fail closed (expired).
	badJSON := base64.RawURLEncoding.EncodeToString([]byte("not-json"))
	c5 := &OIDCCredentials{Token: "aGVh." + badJSON + ".sig"}
	assert.True(t, c5.IsExpired())
}

func TestOIDCCredentials_BuildWhoamiInfo(t *testing.T) {
	// When GetExpiration returns a value, BuildWhoamiInfo should set it.
	texp := time.Now().UTC().Add(30 * time.Minute)
	c := &OIDCCredentials{Token: jwtWithExp(texp)}
	var w WhoamiInfo
	c.BuildWhoamiInfo(&w)
	if assert.NotNil(t, w.Expiration) {
		assert.WithinDuration(t, texp.Truncate(time.Second), w.Expiration.Truncate(time.Second), time.Second)
	}

	// Nil target is tolerated.
	c.BuildWhoamiInfo(nil)
}

func TestOIDCCredentials_Validate(t *testing.T) {
	// Validate is not implemented for OIDC credentials - should return ErrNotImplemented.
	c := &OIDCCredentials{
		Token:    "test-token",
		Provider: "github",
		Audience: "https://github.com/example",
	}

	info, err := c.Validate(context.Background())
	assert.Nil(t, info, "Should not return validation info")
	assert.Error(t, err, "Should return error")
	assert.True(t, errors.Is(err, errUtils.ErrNotImplemented), "Should return ErrNotImplemented")
}

func TestOIDCCredentials_GetExpirationAcceptsFloatNumericDate(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	for name, exp := range map[string]string{"integer": "4102444800", "float": "4102444800.0", "fraction": "4102444800.75"} {
		t.Run(name, func(t *testing.T) {
			payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + exp + `}`))
			c := &OIDCCredentials{Token: header + "." + payload + ".sig"}

			expiration, err := c.GetExpiration()
			require.NoError(t, err)
			require.NotNil(t, expiration)
			assert.Equal(t, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), expiration.UTC())
			assert.False(t, c.IsExpired(), "a future exp must not be reported as expired")
		})
	}
}

func TestOIDCCredentials_GetExpirationClaimEdgeCases(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	token := func(claims string) string {
		return header + "." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".sig"
	}
	future := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := map[string]struct {
		claims      string
		want        *time.Time
		wantErr     bool
		wantExpired bool
	}{
		// Claim names are case-sensitive: a later EXP must not replace exp.
		"EXP after exp":  {claims: `{"exp":4102444800,"EXP":1}`, want: &future},
		"EXP before exp": {claims: `{"EXP":1,"exp":4102444800}`, want: &future},
		"only EXP":       {claims: `{"EXP":1}`},
		"no exp":         {claims: `{"sub":"x"}`},
		"null exp":       {claims: `{"exp":null}`},
		"zero exp":       {claims: `{"exp":0}`},
		// An invalid present exp must not be treated as non-expiring.
		"negative exp":     {claims: `{"exp":-1}`, want: ptrTime(time.Unix(-1, 0).UTC()), wantExpired: true},
		"exp beyond int64": {claims: `{"exp":1e300}`, wantErr: true, wantExpired: true},
		"exp is a string":  {claims: `{"exp":"tomorrow"}`, wantErr: true, wantExpired: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			c := &OIDCCredentials{Token: token(test.claims)}
			expiration, err := c.GetExpiration()
			if test.wantErr {
				require.ErrorIs(t, err, errUtils.ErrAuthOidcUnmarshalFailed)
			} else {
				require.NoError(t, err)
			}
			if test.want == nil {
				assert.Nil(t, expiration)
			} else {
				require.NotNil(t, expiration)
				assert.Equal(t, *test.want, expiration.UTC())
			}
			assert.Equal(t, test.wantExpired, c.IsExpired())
		})
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
