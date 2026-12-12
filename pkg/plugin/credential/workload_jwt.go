package credential

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

// WorkloadJWTContract is the versioned contract for a workload identity token: a JWT that a CI
// platform or other workload identity provider (such as GitHub Actions OIDC) issues for one
// audience. Unlike oidc/v1, it carries no OAuth session: no client ID and no access token.
//
// The data fields are:
//   - token: the compact JWT (sensitive).
//   - audience: the audience the token was requested for; it must be one of the token's aud values.
//   - issuer and subject: the token's iss and sub claims.
//
// The envelope's expires_at is the token's exp claim. The fields are read from the token's
// claims; the signature is not verified, which is the consuming broker's job.
const WorkloadJWTContract = types.WorkloadJWTContract

// Data fields of the workload-jwt/v1 contract.
const (
	workloadToken    = "token"
	workloadAudience = "audience"
	workloadIssuer   = "issuer"
	workloadSubject  = "subject"
)

// workloadFields lists every data field; a payload with any other field is rejected.
var workloadFields = []string{workloadToken, workloadAudience, workloadIssuer, workloadSubject}

// workloadClaims are the claims a workload token must carry.
type workloadClaims struct {
	issuer    string
	subject   string
	audiences []string
	expiresAt time.Time
}

// rejectWorkload reports why a workload token or envelope is invalid. The reason never includes
// the token or its claims, so the error is safe to print.
func rejectWorkload(reason string) error {
	return fmt.Errorf("%w: %s %s", errUtils.ErrPluginProtocol, WorkloadJWTContract, reason)
}

// encodeWorkloadJWT encodes the built-in workload OIDC credential as workload-jwt/v1.
func encodeWorkloadJWT(value types.ICredentials) (*pluginv1.Credentials, error) {
	credential, ok := value.(*types.OIDCCredentials)
	if !ok {
		return nil, errUtils.ErrPluginProtocol
	}
	claims, err := parseWorkloadClaims(credential.Token)
	if err != nil {
		return nil, err
	}
	if err := checkAudience(claims, credential.Audience); err != nil {
		return nil, err
	}
	fields, err := structpb.NewStruct(map[string]any{
		workloadToken:    credential.Token,
		workloadAudience: credential.Audience,
		workloadIssuer:   claims.issuer,
		workloadSubject:  claims.subject,
	})
	if err != nil {
		return nil, errUtils.ErrPluginProtocol
	}
	return &pluginv1.Credentials{
		Type:          WorkloadJWTContract,
		Data:          fields,
		ExpiresAt:     timestamppb.New(claims.expiresAt),
		SensitiveKeys: []string{workloadToken},
	}, nil
}

// decodeWorkloadJWT validates a workload-jwt/v1 envelope against its token and returns the
// built-in workload OIDC credential, which Atmos identities such as aws/assume-role consume.
func decodeWorkloadJWT(envelope *pluginv1.Credentials) (types.ICredentials, error) {
	data, err := workloadData(envelope)
	if err != nil {
		return nil, err
	}
	claims, err := parseWorkloadClaims(data[workloadToken])
	if err != nil {
		return nil, err
	}
	if err := checkAudience(claims, data[workloadAudience]); err != nil {
		return nil, err
	}
	if data[workloadIssuer] != claims.issuer || data[workloadSubject] != claims.subject {
		return nil, rejectWorkload("issuer and subject must match the token's iss and sub claims")
	}
	// The token's own lifetime is the credential's lifetime: the envelope can neither extend nor
	// shorten it, since the token remains usable until exp whatever the envelope says.
	if !envelope.GetExpiresAt().AsTime().Truncate(time.Second).Equal(claims.expiresAt) {
		return nil, rejectWorkload("expires_at must equal the token's exp claim")
	}
	return &types.OIDCCredentials{Token: data[workloadToken], Audience: data[workloadAudience]}, nil
}

// workloadData returns the string fields of a workload-jwt/v1 envelope. Every field is required,
// and unknown fields are rejected so that the contract cannot grow silently.
func workloadData(envelope *pluginv1.Credentials) (map[string]string, error) {
	raw := envelope.GetData().AsMap()
	data := make(map[string]string, len(workloadFields))
	for key, value := range raw {
		if !slices.Contains(workloadFields, key) {
			return nil, rejectWorkload("data has an unsupported field")
		}
		if !validStringCredential(key, value) {
			return nil, rejectWorkload("data fields must be strings")
		}
		data[key] = value.(string)
	}
	for _, key := range workloadFields {
		if data[key] == "" {
			return nil, rejectWorkload("data requires token, audience, issuer and subject")
		}
	}
	return data, nil
}

// parseWorkloadClaims reads the claims of a compact JWT. The token must have three non-empty
// base64url parts, a JSON object header and claims set, and iss, sub, aud and exp claims, and
// must not have expired. The signature is not verified; the consuming broker does that.
func parseWorkloadClaims(token string) (*workloadClaims, error) {
	claims, err := decodeJWTClaims(token)
	if err != nil {
		return nil, err
	}
	issuer, issuerOK := stringClaim(claims, "iss")
	subject, subjectOK := stringClaim(claims, "sub")
	if !issuerOK || !subjectOK {
		return nil, rejectWorkload("token has no iss or sub claim")
	}
	expiresAt, err := expiryClaim(claims["exp"])
	if err != nil {
		return nil, err
	}
	audiences, err := parseAudiences(claims["aud"])
	if err != nil {
		return nil, err
	}
	return &workloadClaims{issuer: issuer, subject: subject, audiences: audiences, expiresAt: expiresAt}, nil
}

// decodeJWTClaims checks the syntax of a compact JWT and returns its claims by exact name, so a
// differently cased claim such as "EXP" can neither replace nor stand in for a registered one.
func decodeJWTClaims(token string) (map[string]json.RawMessage, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return nil, rejectWorkload("token is not a compact JWT")
	}
	var header map[string]json.RawMessage
	if err := decodeJWTSegment(parts[0], &header); err != nil || header == nil {
		return nil, rejectWorkload("token header is not a base64url JSON object")
	}
	var claims map[string]json.RawMessage
	if err := decodeJWTSegment(parts[1], &claims); err != nil || claims == nil {
		return nil, rejectWorkload("token payload is not a base64url JSON claims set")
	}
	if _, err := base64.RawURLEncoding.DecodeString(parts[2]); err != nil {
		return nil, rejectWorkload("token signature is not base64url")
	}
	return claims, nil
}

// decodeJWTSegment decodes one base64url JWT segment as JSON into target.
func decodeJWTSegment(segment string, target any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

// stringClaim returns a non-empty string claim.
func stringClaim(claims map[string]json.RawMessage, name string) (string, bool) {
	var value string
	if err := json.Unmarshal(claims[name], &value); err != nil || value == "" {
		return "", false
	}
	return value, true
}

// expiryClaim reads an exp claim. JWT NumericDate values may be written as integers or as
// floating-point numbers (4102444800 or 4102444800.0); fractional seconds are dropped. The token
// must not have expired.
func expiryClaim(raw json.RawMessage) (time.Time, error) {
	var seconds float64
	if err := json.Unmarshal(raw, &seconds); err != nil || seconds < 1 || seconds >= math.MaxInt64 {
		return time.Time{}, rejectWorkload("token has no valid exp claim")
	}
	expiresAt := time.Unix(int64(seconds), 0).UTC()
	if !time.Now().Before(expiresAt) {
		return time.Time{}, rejectWorkload("token has expired")
	}
	return expiresAt, nil
}

// parseAudiences reads an aud claim, which is either one string or a list of strings.
func parseAudiences(raw json.RawMessage) ([]string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, rejectWorkload("token has no aud claim")
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if single == "" {
			return nil, rejectWorkload("token has no aud claim")
		}
		return []string{single}, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 || slices.Contains(list, "") {
		return nil, rejectWorkload("token aud claim is not a string or a list of strings")
	}
	return list, nil
}

// checkAudience requires the audience the token was requested for to be one of its aud values.
func checkAudience(claims *workloadClaims, audience string) error {
	if audience == "" {
		return rejectWorkload("audience is required")
	}
	if !slices.Contains(claims.audiences, audience) {
		return rejectWorkload("audience is not one of the token's aud values")
	}
	return nil
}
