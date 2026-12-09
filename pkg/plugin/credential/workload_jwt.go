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
// parts and carry iss, sub, aud and exp claims, and must not have expired.
func parseWorkloadClaims(token string) (*workloadClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return nil, rejectWorkload("token is not a compact JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, rejectWorkload("token payload is not base64url")
	}
	var claims struct {
		Issuer   string          `json:"iss"`
		Subject  string          `json:"sub"`
		Audience json.RawMessage `json:"aud"`
		Expiry   *float64        `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, rejectWorkload("token payload is not a JSON claims set")
	}
	if claims.Issuer == "" || claims.Subject == "" {
		return nil, rejectWorkload("token has no iss or sub claim")
	}
	if claims.Expiry == nil || *claims.Expiry <= 0 || *claims.Expiry > math.MaxInt64 {
		return nil, rejectWorkload("token has no valid exp claim")
	}
	expiresAt := time.Unix(int64(*claims.Expiry), 0).UTC()
	if !time.Now().Before(expiresAt) {
		return nil, rejectWorkload("token has expired")
	}
	audiences, err := parseAudiences(claims.Audience)
	if err != nil {
		return nil, err
	}
	return &workloadClaims{issuer: claims.Issuer, subject: claims.Subject, audiences: audiences, expiresAt: expiresAt}, nil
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
