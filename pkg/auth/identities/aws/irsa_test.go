package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	errUtils "github.com/cloudposse/atmos/errors"

	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

func TestIRSATokenExchange(t *testing.T) {
	t.Setenv("AWS_ROLE_ARN", "arn:aws:iam::123456789012:role/demo")
	t.Setenv("AWS_ACCESS_KEY_ID", "unrelated")
	file := filepath.Join(t.TempDir(), "token")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", file)
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("Action") != "AssumeRoleWithWebIdentity" || r.FormValue("WebIdentityToken") == "" || r.FormValue("RoleSessionName") != "runner-test" || r.FormValue("DurationSeconds") != "900" || r.Header.Get("Authorization") != "" {
			http.Error(w, "invalid exchange", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>exchanged</AccessKeyId><SecretAccessKey>test</SecretAccessKey><SessionToken>temporary</SessionToken></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>"))
	}))
	defer sts.Close()
	id, err := NewIRSAIdentity("runner", &schema.Identity{Kind: types.IdentityKindAWSIRSA, Principal: map[string]any{"audience": "sts.amazonaws.com", "session_name": "runner-test", "duration": "15m"}, Spec: map[string]any{"endpoint_url": sts.URL}})
	require.NoError(t, err)
	_, err = id.Authenticate(context.Background(), nil)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	require.NoError(t, os.WriteFile(file, []byte("projected"), 0o600))
	_, err = id.Authenticate(context.Background(), nil)
	require.ErrorContains(t, err, "audience")
	// The emulator handles signature validation. The local identity only checks aud.
	claims := jwt.MapClaims{"aud": "sts.amazonaws.com"}
	token, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(token), 0o600))
	creds, err := id.Authenticate(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, "exchanged", creds.(*types.AWSCredentials).AccessKeyID)
}
