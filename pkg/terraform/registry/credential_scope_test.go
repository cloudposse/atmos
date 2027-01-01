package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/http/proxy"
)

// multiHostClient routes requests for each named host to a local test server.
type multiHostClient struct {
	targets map[string]string // host -> test server base URL.
}

func (c *multiHostClient) Do(req *http.Request) (*http.Response, error) {
	target, ok := c.targets[req.URL.Host]
	if !ok {
		return http.DefaultClient.Do(req)
	}
	rebuilt, err := http.NewRequestWithContext(req.Context(), req.Method, target+req.URL.RequestURI(), req.Body)
	if err != nil {
		return nil, err
	}
	rebuilt.Header = req.Header
	return http.DefaultClient.Do(rebuilt)
}

// authRecorder records the Authorization header seen per request path.
type authRecorder struct {
	mu   sync.Mutex
	seen map[string]string
}

func (a *authRecorder) record(r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen == nil {
		a.seen = map[string]string{}
	}
	a.seen[r.URL.Path] = r.Header.Get("Authorization")
}

func (a *authRecorder) get(path string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.seen[path]
	return v, ok
}

func TestProviderMirror_CredentialsStayOnRegistryHost(t *testing.T) {
	zip := []byte("PK\x03\x04 provider zip")
	sum := sha256.Sum256(zip)
	rec := &authRecorder{}

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		_, _ = w.Write(zip)
	}))
	t.Cleanup(cdn.Close)

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/terraform.json", func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		_, _ = w.Write([]byte(`{"providers.v1":"/v1/providers/"}`))
	})
	mux.HandleFunc("/v1/providers/hashicorp/aws/5.95.0/download/linux/amd64", func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		_ = json.NewEncoder(w).Encode(registryDownload{
			Filename:    "terraform-provider-aws_5.95.0_linux_amd64.zip",
			DownloadURL: "https://releases.example.com/aws/linux_amd64.zip",
			Shasum:      hex.EncodeToString(sum[:]),
		})
	})
	reg := httptest.NewServer(mux)
	t.Cleanup(reg.Close)

	client := &multiHostClient{targets: map[string]string{
		"registry.terraform.io": reg.URL,
		"releases.example.com":  cdn.URL,
	}}
	srv := proxy.NewServer(proxy.Options{
		Mirrors: []proxy.Mirror{NewProviderMirror(client)},
		Store:   proxy.NewFileStore(t.TempDir()),
		Client:  client,
	})
	_, err := srv.Start(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		srv.BaseURL()+"providers/registry.terraform.io/hashicorp/aws/terraform-provider-aws_5.95.0_linux_amd64.zip", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer registry-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, zip, body)

	// The registry host itself receives Terraform's credentials.
	got, ok := rec.get("/v1/providers/hashicorp/aws/5.95.0/download/linux/amd64")
	require.True(t, ok)
	assert.Equal(t, "Bearer registry-token", got)

	// The download URL on another host does not.
	got, ok = rec.get("/aws/linux_amd64.zip")
	require.True(t, ok, "the archive must have been fetched")
	assert.Empty(t, got)
}

func TestModuleMirror_PassthroughKeepsCredentialsOnRegistryHost(t *testing.T) {
	m := NewModuleMirror(&fakeResolver{})
	r := httptest.NewRequest(http.MethodGet, "/modules/registry.terraform.io/ns/name/aws/extra/endpoint", nil)
	route, err := m.Route(r)
	require.NoError(t, err)
	assert.Equal(t, "registry.terraform.io", route.CredentialHost)
	assert.True(t, strings.HasPrefix(route.Upstream.URL, "https://registry.terraform.io/"))
}
