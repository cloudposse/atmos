package step

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/api"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Verify the fixture's canonical request independently of the SDK signer.
// Never include the authorization header in a test failure.
func validFixtureSignature(r *http.Request) bool {
	stamp := r.Header.Get("X-Amz-Date")
	if len(stamp) != 16 || r.Header.Get("X-Amz-Security-Token") != "synthetic-token" {
		return false
	}
	day := stamp[:8]
	scope := day + "/us-east-1/s3/aws4_request"
	headers := "host;x-amz-content-sha256;x-amz-date;x-amz-security-token"
	digest := sha256.Sum256(nil)
	empty := hex.EncodeToString(digest[:])
	if r.Header.Get("X-Amz-Content-Sha256") != empty {
		return false
	}
	canonical := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, "host:" + r.Host, "x-amz-content-sha256:" + empty, "x-amz-date:" + stamp, "x-amz-security-token:synthetic-token", "", headers, empty}, "\n")
	hash := sha256.Sum256([]byte(canonical))
	key := []byte("AWS4synthetic-secret")
	for _, part := range []string{day, "us-east-1", "s3", "aws4_request", "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(hash[:])} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	expected := "AWS4-HMAC-SHA256 Credential=synthetic-key/" + scope + ", SignedHeaders=" + headers + ", Signature=" + hex.EncodeToString(key)
	return hmac.Equal([]byte(expected), []byte(r.Header.Get("Authorization")))
}

func TestHTTPS3Read(t *testing.T) {
	t.Parallel()
	var hits, valid atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !validFixtureSignature(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		changed := r.Clone(r.Context())
		changed.URL.Path += "/other"
		if validFixtureSignature(changed) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		valid.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
		case "/error":
			http.Error(w, "private-state-sentinel", http.StatusForbidden)
		default:
			_, _ = io.WriteString(w, "verified")
		}
	}))
	defer server.Close()
	vars := NewVariables()
	vars.Env = make(map[string]string)
	for key, value := range map[string]string{"FIX_ENDPOINT": server.URL, "FIX_REGION": "us-east-1", "FIX_ACCESS_KEY_ID": "synthetic-key", "FIX_SECRET_ACCESS_KEY": "synthetic-secret", "FIX_SESSION_TOKEN": "synthetic-token", "HTTP_PROXY": server.URL + "/target"} {
		vars.SetEnv(key, value)
	}
	handler := mustGetHTTPHandler(t)
	step, err := decodeAutomationStep(&api.StepCall{Type: "http", Configuration: map[string]any{"url": server.URL + "/bucket/key", "s3_read": "FIX", "follow_redirects": false, "output": "none"}})
	require.NoError(t, err)
	require.NoError(t, handler.Validate(step))
	for _, method := range []string{"GET", "HEAD"} {
		step.Method = method
		_, err = handler.Execute(t.Context(), step, vars)
		require.NoError(t, err)
	}
	step.Method = "GET"
	for _, path := range []string{"/redirect", "/error"} {
		step.URL = server.URL + path
		result, requestErr := handler.Execute(t.Context(), step, vars)
		require.Error(t, requestErr)
		require.Nil(t, result)
		require.NotContains(t, requestErr.Error(), "private-state-sentinel")
	}
	require.EqualValues(t, 4, hits.Load())
	require.EqualValues(t, 4, valid.Load())
}

func TestHTTPS3ReadRejectsUnsafeInputs(t *testing.T) {
	t.Parallel()
	follow := false
	step := schema.WorkflowStep{S3Read: "FIX", FollowRedirects: &follow, Output: "none"}
	vars := NewVariables()
	vars.Env = make(map[string]string)
	vars.SetEnv("FIX_ENDPOINT", "http://127.0.0.1")
	vars.SetEnv("FIX_REGION", "us-east-1")
	vars.SetEnv("AWS_ACCESS_KEY_ID", "ambient")
	vars.SetEnv("AWS_SECRET_ACCESS_KEY", "ambient")
	req := httpRequest{method: "GET", url: "http://127.0.0.1/bucket"}
	reject := func(r httpRequest) {
		t.Helper()
		signer, err := prepareS3Read(&step, &r, vars)
		require.Error(t, err)
		require.Nil(t, signer)
	}
	reject(req)
	vars.SetEnv("FIX_ACCESS_KEY_ID", "synthetic-key")
	reject(req)
	vars.SetEnv("FIX_SECRET_ACCESS_KEY", "synthetic-secret")
	for _, url := range []string{"http://127.0.0.1:9999/bucket", "http://user@127.0.0.1/bucket", req.url + "?signed=value"} {
		reject(httpRequest{method: "GET", url: url})
	}
	reject(httpRequest{url: req.url, method: "POST"})
	reject(httpRequest{url: req.url, method: "GET", body: []byte("body")})
	reject(httpRequest{url: req.url, method: "GET", headers: map[string]string{"Authorization": "conflict"}})
	step.S3Read = "AWS"
	reject(req)
	step.S3Read = "FIX"
	follow = true
	reject(req)
}

func TestSignedReadTransport(t *testing.T) {
	env := map[string]string{"ACCESS_KEY_ID": "test", "SECRET_ACCESS_KEY": "test"}
	get := func(k string) string { return env[k] }
	for _, origin := range []string{"https://example.org", "http://127.0.0.1:4566", "http://[::1]:4566", "http://aws:4566"} {
		require.True(t, secureS3Origin(origin, "FLOCI", get))
	}
	for _, origin := range []string{"http://example.org", "http://127.0.0.1.example.org", "http://aws:9999", "http://10.0.0.1"} {
		require.False(t, secureS3Origin(origin, "FLOCI", get))
	}
	require.False(t, secureS3Origin("http://aws:4566", "OTHER", get))
	env["SESSION_TOKEN"] = "synthetic"
	require.False(t, secureS3Origin("http://aws:4566", "FLOCI", get))
}
