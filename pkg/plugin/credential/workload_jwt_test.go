package credential

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

const (
	workloadIssuerValue  = "https://token.actions.githubusercontent.com"
	workloadSubjectValue = "repo:acme/infra:ref:refs/heads/main"
	workloadAudienceSTS  = "sts.amazonaws.com"
	// The signature placeholder; the contract does not verify signatures.
	workloadSignature = "c2lnbmF0dXJl"
)

// workloadTokenWith builds a compact JWT with the given claims. A nil claim value is left out.
func workloadTokenWith(t *testing.T, claims map[string]any) string {
	t.Helper()
	present := map[string]any{}
	for key, value := range claims {
		if value != nil {
			present[key] = value
		}
	}
	payload, err := json.Marshal(present)
	require.NoError(t, err)
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(payload) + "." + workloadSignature
}

// validClaims are the claims of a GitHub Actions token that expires in an hour.
func validClaims(expiresAt time.Time) map[string]any {
	return map[string]any{"iss": workloadIssuerValue, "sub": workloadSubjectValue, "aud": workloadAudienceSTS, "exp": expiresAt.Unix()}
}

func workloadCredentials(t *testing.T, claims map[string]any) *types.OIDCCredentials {
	t.Helper()
	return &types.OIDCCredentials{Token: workloadTokenWith(t, claims), Provider: "github", Audience: workloadAudienceSTS}
}

func TestWorkloadOIDCCredentialsEncodeAsWorkloadJWT(t *testing.T) {
	t.Parallel()
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	credentials := workloadCredentials(t, validClaims(expiresAt))

	// The built-in credential that github/oidc returns had no native encoder (#3855).
	encoded, err := New().Encode(credentials, []string{"workload-jwt/v1"})
	require.NoError(t, err)

	assert.Equal(t, "workload-jwt/v1", encoded.GetType())
	assert.Equal(t, map[string]any{
		"token":    credentials.Token,
		"audience": workloadAudienceSTS,
		"issuer":   workloadIssuerValue,
		"subject":  workloadSubjectValue,
	}, encoded.GetData().AsMap(), "only real claims and the requested audience are sent, no invented OAuth fields")
	assert.Equal(t, expiresAt, encoded.GetExpiresAt().AsTime(), "the envelope lifetime is the token's exp")
	assert.Equal(t, []string{"token"}, encoded.GetSensitiveKeys())

	decoded, err := New().Decode(encoded, []string{"workload-jwt/v1"})
	require.NoError(t, err)
	require.IsType(t, &types.OIDCCredentials{}, decoded, "Atmos identities such as aws/assume-role consume the decoded token")
	assert.Equal(t, credentials.Token, decoded.(*types.OIDCCredentials).Token)
	assert.Equal(t, workloadAudienceSTS, decoded.(*types.OIDCCredentials).Audience)
}

func TestWorkloadJWTAcceptsAFloatingPointExpiry(t *testing.T) {
	t.Parallel()
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	// A JWT NumericDate may be a floating-point number; json.Marshal would print an integer.
	payload := fmt.Sprintf(`{"iss":%q,"sub":%q,"aud":%q,"exp":%d.0}`, workloadIssuerValue, workloadSubjectValue, workloadAudienceSTS, expiresAt.Unix())
	token := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + workloadSignature // gitleaks:allow -- Fake unsigned JWT for a unit test.
	credentials := &types.OIDCCredentials{Token: token, Audience: workloadAudienceSTS}

	encoded, err := New().Encode(credentials, []string{"workload-jwt/v1"})
	require.NoError(t, err)
	assert.Equal(t, expiresAt, encoded.GetExpiresAt().AsTime())

	decoded, err := New().Decode(encoded, []string{"workload-jwt/v1"})
	require.NoError(t, err)
	expiration, err := decoded.GetExpiration()
	require.NoError(t, err)
	require.NotNil(t, expiration)
	assert.Equal(t, expiresAt, expiration.UTC(), "the decoded credential keeps the accepted lifetime")
	assert.False(t, decoded.IsExpired())
}

func TestWorkloadJWTDecodedCredentialIgnoresDifferentlyCasedExpiry(t *testing.T) {
	t.Parallel()
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	// A later "EXP" must not replace "exp" in the codec or in the decoded credential.
	payload := fmt.Sprintf(`{"iss":%q,"sub":%q,"aud":%q,"exp":%d,"EXP":1}`, workloadIssuerValue, workloadSubjectValue, workloadAudienceSTS, expiresAt.Unix())
	credentials := &types.OIDCCredentials{Token: "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + workloadSignature, Audience: workloadAudienceSTS} // gitleaks:allow -- Fake unsigned JWT for a unit test.

	encoded, err := New().Encode(credentials, []string{"workload-jwt/v1"})
	require.NoError(t, err)
	assert.Equal(t, expiresAt, encoded.GetExpiresAt().AsTime())

	decoded, err := New().Decode(encoded, []string{"workload-jwt/v1"})
	require.NoError(t, err)
	expiration, err := decoded.GetExpiration()
	require.NoError(t, err)
	require.NotNil(t, expiration)
	assert.Equal(t, expiresAt, expiration.UTC())
	assert.False(t, decoded.IsExpired())
}

func TestWorkloadJWTAcceptsAnAudienceList(t *testing.T) {
	t.Parallel()
	claims := validClaims(time.Now().Add(time.Hour))
	claims["aud"] = []string{"https://github.com/acme", workloadAudienceSTS}
	encoded, err := New().Encode(workloadCredentials(t, claims), []string{"workload-jwt/v1"})
	require.NoError(t, err)
	assert.Equal(t, workloadAudienceSTS, encoded.GetData().AsMap()["audience"])
}

func TestWorkloadJWTRejectsInvalidTokens(t *testing.T) {
	t.Parallel()
	future := time.Now().Add(time.Hour)
	withClaim := func(key string, value any) map[string]any {
		claims := validClaims(future)
		claims[key] = value
		return claims
	}
	// withClaims sets several claims, for claim names that differ only in case.
	withClaims := func(set map[string]any) map[string]any {
		claims := validClaims(future)
		for key, value := range set {
			claims[key] = value
		}
		return claims
	}
	payload := func(t *testing.T) string {
		t.Helper()
		parts := strings.Split(workloadTokenWith(t, validClaims(future)), ".")
		return parts[1]
	}
	tests := map[string]struct {
		token    func(t *testing.T) string
		audience string
	}{
		"expired":             {token: func(t *testing.T) string { return workloadTokenWith(t, validClaims(time.Now().Add(-time.Minute))) }},
		"no exp claim":        {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("exp", nil)) }},
		"zero exp claim":      {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("exp", 0)) }},
		"exp beyond int64":    {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("exp", 1e300)) }},
		"exp is not a number": {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("exp", "tomorrow")) }},
		"no aud claim":        {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("aud", nil)) }},
		"empty aud claim":     {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("aud", "")) }},
		"empty aud list":      {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("aud", []string{})) }},
		"aud list with a number": {token: func(t *testing.T) string {
			return workloadTokenWith(t, withClaim("aud", []any{workloadAudienceSTS, 7}))
		}},
		"wrong audience":          {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("aud", "https://github.com/acme")) }},
		"missing audience":        {token: func(t *testing.T) string { return workloadTokenWith(t, validClaims(future)) }, audience: "-"},
		"no iss claim":            {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("iss", nil)) }},
		"no sub claim":            {token: func(t *testing.T) string { return workloadTokenWith(t, withClaim("sub", nil)) }},
		"not a JWT":               {token: func(*testing.T) string { return "opaque-token" }},
		"encrypted JWT (5 parts)": {token: func(*testing.T) string { return "a.b.c.d.e" }},
		"empty signature": {token: func(t *testing.T) string {
			return strings.TrimSuffix(workloadTokenWith(t, validClaims(future)), workloadSignature)
		}},
		"payload is not base64url": {token: func(*testing.T) string { return "eyJhbGciOiJSUzI1NiJ9.***." + workloadSignature }},
		"payload is not JSON": {token: func(*testing.T) string {
			return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte("not json")) + "." + workloadSignature
		}},
		"header is not base64url": {token: func(t *testing.T) string { return "***." + payload(t) + "." + workloadSignature }},
		"header is not a JSON object": {token: func(t *testing.T) string {
			return base64.RawURLEncoding.EncodeToString([]byte(`["RS256"]`)) + "." + payload(t) + "." + workloadSignature
		}},
		"signature is not base64url": {token: func(t *testing.T) string { return "eyJhbGciOiJSUzI1NiJ9." + payload(t) + ".***" }},
		"payload is a JSON array": {token: func(*testing.T) string {
			return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(`[1]`)) + "." + workloadSignature
		}},
		// Claim names are case-sensitive: a differently cased claim neither extends nor satisfies a registered one.
		"upper-case EXP cannot extend an expired exp": {token: func(t *testing.T) string {
			return workloadTokenWith(t, withClaims(map[string]any{"exp": time.Now().Add(-time.Minute).Unix(), "EXP": future.Unix()}))
		}},
		"upper-case EXP is not an exp claim": {token: func(t *testing.T) string {
			return workloadTokenWith(t, withClaims(map[string]any{"exp": nil, "EXP": future.Unix()}))
		}},
		"upper-case ISS is not an iss claim": {token: func(t *testing.T) string {
			return workloadTokenWith(t, withClaims(map[string]any{"iss": nil, "ISS": workloadIssuerValue}))
		}},
		"upper-case AUD is not an aud claim": {token: func(t *testing.T) string {
			return workloadTokenWith(t, withClaims(map[string]any{"aud": nil, "AUD": workloadAudienceSTS}))
		}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			credentials := &types.OIDCCredentials{Token: test.token(t), Audience: workloadAudienceSTS}
			if test.audience == "-" {
				credentials.Audience = ""
			}
			_, err := New().Encode(credentials, []string{"workload-jwt/v1"})
			require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
			requireSecretSafe(t, err, credentials.Token)
		})
	}
}

func TestWorkloadJWTRoutesOnlyToAcceptingIdentities(t *testing.T) {
	t.Parallel()
	credentials := workloadCredentials(t, validClaims(time.Now().Add(time.Hour)))
	for name, accepted := range map[string][]string{
		"OAuth session only":  {"oidc/v1"},
		"AWS only":            {"aws/v1"},
		"nothing":             nil,
		"similar name":        {"workload-jwt/v2"},
		"case is significant": {"Workload-JWT/v1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := New().Encode(credentials, accepted)
			require.ErrorIs(t, err, errUtils.ErrPluginProtocol, "an identity that does not accept workload-jwt/v1 never receives the token")
			requireSecretSafe(t, err, credentials.Token)
		})
	}
	encoded, err := New().Encode(credentials, []string{"oidc/v1", "workload-jwt/v1"})
	require.NoError(t, err)
	assert.Equal(t, "workload-jwt/v1", encoded.GetType())
}

func TestOAuthSessionContractStillRequiresSessionFields(t *testing.T) {
	t.Parallel()
	// A workload token presented as oidc/v1 lacks client_id and access_token: the OAuth contract
	// keeps rejecting it rather than accepting fabricated session metadata.
	encoded, err := New().Encode(workloadCredentials(t, validClaims(time.Now().Add(time.Hour))), []string{"workload-jwt/v1"})
	require.NoError(t, err)
	encoded.Type = "oidc/v1"
	_, err = New().Decode(encoded, []string{"oidc/v1"})
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
}

func TestWorkloadJWTDecodeRejectsInconsistentEnvelopes(t *testing.T) {
	t.Parallel()
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	token := workloadTokenWith(t, validClaims(expiresAt))
	valid := func() map[string]any {
		return map[string]any{"token": token, "audience": workloadAudienceSTS, "issuer": workloadIssuerValue, "subject": workloadSubjectValue}
	}
	tests := map[string]struct {
		change    func(data map[string]any)
		expiresAt time.Time
	}{
		"unsupported field":       {change: func(data map[string]any) { data["client_id"] = "invented" }},
		"non-string field":        {change: func(data map[string]any) { data["audience"] = 7.0 }},
		"missing token":           {change: func(data map[string]any) { delete(data, "token") }},
		"missing audience":        {change: func(data map[string]any) { delete(data, "audience") }},
		"empty subject":           {change: func(data map[string]any) { data["subject"] = "" }},
		"issuer differs":          {change: func(data map[string]any) { data["issuer"] = "https://other.example" }},
		"subject differs":         {change: func(data map[string]any) { data["subject"] = "repo:other/repo" }},
		"audience not in token":   {change: func(data map[string]any) { data["audience"] = "https://github.com/acme" }},
		"malformed token":         {change: func(data map[string]any) { data["token"] = "opaque" }},
		"lifetime extended":       {expiresAt: expiresAt.Add(time.Minute)},
		"lifetime shortened":      {expiresAt: expiresAt.Add(-time.Minute)},
		"expired envelope":        {expiresAt: time.Now().Add(-time.Minute)},
		"token value is too long": {change: func(data map[string]any) { data["token"] = string(make([]byte, maxCredentialValueBytes+1)) }},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := valid()
			if test.change != nil {
				test.change(data)
			}
			fields, err := structpb.NewStruct(data)
			require.NoError(t, err)
			lifetime := expiresAt
			if !test.expiresAt.IsZero() {
				lifetime = test.expiresAt
			}
			_, err = New().Decode(&pluginv1.Credentials{Type: "workload-jwt/v1", Data: fields, ExpiresAt: timestamppb.New(lifetime)}, []string{"workload-jwt/v1"})
			require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
			requireSecretSafe(t, err, token)
		})
	}

	// The unchanged envelope decodes, so each case above fails for its own reason.
	fields, err := structpb.NewStruct(valid())
	require.NoError(t, err)
	_, err = New().Decode(&pluginv1.Credentials{Type: "workload-jwt/v1", Data: fields, ExpiresAt: timestamppb.New(expiresAt)}, []string{"workload-jwt/v1"})
	require.NoError(t, err)
}

func TestUnsupportedCredentialTypesStayFailClosed(t *testing.T) {
	t.Parallel()
	_, err := New().Encode(&types.AzureCredentials{AccessToken: "secret"}, []string{"workload-jwt/v1"})
	require.ErrorIs(t, err, errUtils.ErrInvalidCredentialCodec, "a type without an encoder is never guessed into a contract")
	_, err = encodeWorkloadJWT(&types.AWSCredentials{})
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
}

// requireSecretSafe fails when an error message could reveal the token, its claims, or its subject.
func requireSecretSafe(t *testing.T, err error, token string) {
	t.Helper()
	message := err.Error()
	assert.NotContains(t, message, workloadSignature)
	assert.NotContains(t, message, workloadSubjectValue)
	assert.NotContains(t, message, "eyJhbGciOiJSUzI1NiJ9", "the token header must not be printed")
	if token != "" {
		assert.NotContains(t, message, token)
	}
}
