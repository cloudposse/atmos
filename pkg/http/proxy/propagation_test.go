package proxy

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildUpstreamRequest_ExportedWrapper(t *testing.T) {
	inbound, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1234/obj/aws.zip", nil)
	require.NoError(t, err)
	inbound.Header.Set("User-Agent", "Terraform/1.9.0 Atmos/1.2.3")

	req, err := BuildUpstreamRequest(t.Context(), inbound, UpstreamRequest{URL: "https://registry.example.com/aws.zip"})
	require.NoError(t, err)
	assert.Equal(t, "https://registry.example.com/aws.zip", req.URL.String())
	assert.Equal(t, "Terraform/1.9.0 Atmos/1.2.3", req.Header.Get("User-Agent"))
}

func TestBuildUpstreamRequest_ForwardsHeadersAndUserAgent(t *testing.T) {
	inbound, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1234/obj/aws.zip", nil)
	require.NoError(t, err)
	inbound.Header.Set("User-Agent", "Terraform/1.9.0 (+https://www.terraform.io) Atmos/1.2.3")
	inbound.Header.Set("Authorization", "Bearer user-token")
	inbound.Header.Set("X-Custom-Registry-Header", "keep-me")
	inbound.Header.Set("Connection", "keep-alive") // hop-by-hop, must be dropped.

	up := UpstreamRequest{URL: "https://registry.example.com/aws.zip", CredentialHost: "registry.example.com"}
	req, err := buildUpstreamRequest(t.Context(), inbound, up)
	require.NoError(t, err)

	// User-Agent forwarded verbatim (Atmos identity rides inside Terraform's UA).
	assert.Equal(t, "Terraform/1.9.0 (+https://www.terraform.io) Atmos/1.2.3", req.Header.Get("User-Agent"))
	// Credentials and custom headers forwarded.
	assert.Equal(t, "Bearer user-token", req.Header.Get("Authorization"))
	assert.Equal(t, "keep-me", req.Header.Get("X-Custom-Registry-Header"))
	// Hop-by-hop header dropped.
	assert.Empty(t, req.Header.Get("Connection"))
}

func TestBuildUpstreamRequest_TFTokenFallback(t *testing.T) {
	t.Setenv("TF_TOKEN_registry_example_com", "env-token")
	inbound, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1234/obj/aws.zip", nil)
	require.NoError(t, err)

	up := UpstreamRequest{URL: "https://registry.example.com/aws.zip"}
	req, err := buildUpstreamRequest(t.Context(), inbound, up)
	require.NoError(t, err)
	assert.Equal(t, "Bearer env-token", req.Header.Get("Authorization"))
}

func TestBuildUpstreamRequest_InboundAuthBeatsTFToken(t *testing.T) {
	t.Setenv("TF_TOKEN_registry_example_com", "env-token")
	inbound, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1234/obj/aws.zip", nil)
	require.NoError(t, err)
	inbound.Header.Set("Authorization", "Bearer inbound-token")

	up := UpstreamRequest{URL: "https://registry.example.com/aws.zip", CredentialHost: "registry.example.com"}
	req, err := buildUpstreamRequest(t.Context(), inbound, up)
	require.NoError(t, err)
	assert.Equal(t, "Bearer inbound-token", req.Header.Get("Authorization"))
}

func TestBuildUpstreamRequest_FallbackUserAgentWhenAbsent(t *testing.T) {
	inbound, err := http.NewRequest(http.MethodGet, "http://127.0.0.1/obj/x", nil)
	require.NoError(t, err)
	inbound.Header.Del("User-Agent")

	req, err := buildUpstreamRequest(t.Context(), inbound, UpstreamRequest{URL: "https://r.example.com/x"})
	require.NoError(t, err)
	assert.Contains(t, req.Header.Get("User-Agent"), "Atmos/")
}

func TestBuildUpstreamRequest_CredentialsOnlyForRegistryHost(t *testing.T) {
	tests := []struct {
		name           string
		url            string
		credentialHost string
		want           bool
	}{
		{"same https host", "https://registry.example.com/v1/x", "registry.example.com", true},
		{"same host with explicit default port", "https://registry.example.com:443/v1/x", "registry.example.com", true},
		{"same host and custom port", "https://registry.example.com:8443/v1/x", "registry.example.com:8443", true},
		{"host differs only in case and trailing dot", "https://Registry.Example.com./v1/x", "registry.example.com", true},
		{"other host", "https://releases.example.com/aws.zip", "registry.example.com", false},
		{"subdomain of the registry", "https://cdn.registry.example.com/aws.zip", "registry.example.com", false},
		{"same host over http", "http://registry.example.com/v1/x", "registry.example.com", false},
		{"same host on another port", "https://registry.example.com:8443/v1/x", "registry.example.com", false},
		{"no credential host", "https://registry.example.com/v1/x", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inbound, err := http.NewRequest(http.MethodGet, "https://127.0.0.1:1234/providers/x", nil)
			require.NoError(t, err)
			inbound.Header.Set("Authorization", "Bearer inbound-token")
			inbound.Header.Set("Cookie", "session=abc")
			inbound.Header.Set("Proxy-Authorization", "Basic proxy")
			inbound.Header.Set("X-Custom-Registry-Header", "keep-me")

			req, err := buildUpstreamRequest(t.Context(), inbound, UpstreamRequest{URL: tt.url, CredentialHost: tt.credentialHost})
			require.NoError(t, err)

			if tt.want {
				assert.Equal(t, "Bearer inbound-token", req.Header.Get("Authorization"))
				assert.Equal(t, "session=abc", req.Header.Get("Cookie"))
			} else {
				assert.Empty(t, req.Header.Get("Authorization"))
				assert.Empty(t, req.Header.Get("Cookie"))
			}
			assert.Empty(t, req.Header.Get("Proxy-Authorization"), "proxy credentials are never forwarded")
			assert.Equal(t, "keep-me", req.Header.Get("X-Custom-Registry-Header"), "non-credential headers are still forwarded")
		})
	}
}

func TestBuildUpstreamRequest_TFTokenNotSentOverHTTP(t *testing.T) {
	t.Setenv("TF_TOKEN_registry_example_com", "env-token")

	req, err := buildUpstreamRequest(t.Context(), nil, UpstreamRequest{URL: "http://registry.example.com/aws.zip"})
	require.NoError(t, err)
	assert.Empty(t, req.Header.Get("Authorization"))

	req, err = buildUpstreamRequest(t.Context(), nil, UpstreamRequest{URL: "https://registry.example.com/aws.zip"})
	require.NoError(t, err)
	assert.Equal(t, "Bearer env-token", req.Header.Get("Authorization"))
}

func TestWithCredentialHost(t *testing.T) {
	assert.Equal(t, "route.example.com", withCredentialHost(UpstreamRequest{}, "route.example.com").CredentialHost)
	assert.Equal(t, "own.example.com", withCredentialHost(UpstreamRequest{CredentialHost: "own.example.com"}, "route.example.com").CredentialHost)
}
