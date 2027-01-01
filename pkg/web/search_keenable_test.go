package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestNewKeenableEngine(t *testing.T) {
	engine := NewKeenableEngine("test-keenable-key", "")
	require.NotNil(t, engine)
	assert.Equal(t, "test-keenable-key", engine.apiKey)
	assert.Equal(t, KeenableDefaultBaseURL, engine.baseURL)
	assert.NotNil(t, engine.client)
}

func TestKeenableEngine_Search_Success(t *testing.T) {
	var gotMethod, gotAPIKey, gotContentType string
	var gotPayload struct {
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
		NumResults int    `json:"num_results"`
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAPIKey = r.Header.Get("X-API-Key")
		gotContentType = r.Header.Get("Content-Type")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotPayload))

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Atmos Docs","url":"https://atmos.tools","snippet":"Workflow automation for Terraform"}]}`))
	}))
	defer server.Close()

	engine := NewKeenableEngine("kn_test_key", server.URL)
	resp, err := engine.Search(context.Background(), "atmos terraform", 5)
	require.NoError(t, err)
	require.NotNil(t, resp)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "kn_test_key", gotAPIKey)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "atmos terraform", gotPayload.Query)
	assert.Equal(t, 5, gotPayload.MaxResults)
	assert.Equal(t, 0, gotPayload.NumResults, "Keenable API expects max_results, not num_results")

	assert.Equal(t, "atmos terraform", resp.Query)
	assert.Equal(t, 1, resp.Count)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, "Atmos Docs", resp.Results[0].Title)
	assert.Equal(t, "https://atmos.tools", resp.Results[0].URL)
	assert.Equal(t, "Workflow automation for Terraform", resp.Results[0].Description)
}

func TestKeenableEngine_Search_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid api key"))
	}))
	defer server.Close()

	engine := NewKeenableEngine("bad-key", server.URL)
	resp, err := engine.Search(context.Background(), "atmos", 3)
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	assert.Contains(t, err.Error(), "HTTP 401")
}

func TestKeenableEngine_Search_RejectsCrossOriginRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/steal-key", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	engine := NewKeenableEngine("kn_test_key", server.URL)
	resp, err := engine.Search(context.Background(), "atmos", 3)
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	assert.Contains(t, err.Error(), "cross-origin redirect rejected")
}

func TestKeenableEngine_Search_RejectsInsecureRemoteBaseURL(t *testing.T) {
	engine := NewKeenableEngine("kn_test_key", "http://search.example.com/v1/search")
	resp, err := engine.Search(context.Background(), "atmos", 3)
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureBaseURL)
}

func TestNewSearchEngine_Keenable(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			WebSearch: schema.AIWebSearchSettings{
				KeenableAPIKey:  "kn_test_key",
				KeenableBaseURL: "https://search.example.com/v1/search",
			},
		},
	}

	engine := NewSearchEngine(atmosConfig)
	keenableEngine, ok := engine.(*KeenableEngine)
	require.True(t, ok, "Expected KeenableEngine type")
	assert.Equal(t, "kn_test_key", keenableEngine.apiKey)
	assert.Equal(t, "https://search.example.com/v1/search", keenableEngine.baseURL)
}

func TestNewSearchEngine_GooglePrecedenceOverKeenable(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			WebSearch: schema.AIWebSearchSettings{
				GoogleAPIKey:   "google-key",
				GoogleCSEID:    "google-cse",
				KeenableAPIKey: "kn_test_key",
			},
		},
	}

	_, ok := NewSearchEngine(atmosConfig).(*GoogleEngine)
	assert.True(t, ok, "Expected GoogleEngine to keep existing precedence when both are configured")
}

func TestNormalizeOrigin_IPv6ZoneCasePreserved(t *testing.T) {
	// Host is set directly because url.Parse requires zone separators to be percent-encoded in URLs.
	upperZone := &url.URL{Scheme: "https", Host: "[fe80::1%ETH0]:443"}
	lowerZone := &url.URL{Scheme: "https", Host: "[fe80::1%eth0]:443"}
	equivalent := &url.URL{Scheme: "HTTPS", Host: "[FE80::1%ETH0]:443"}

	assert.NotEqual(t, normalizeOrigin(upperZone), normalizeOrigin(lowerZone))
	assert.Equal(t, normalizeOrigin(upperZone), normalizeOrigin(equivalent))
	assert.Equal(t, "https://[fe80::1%ETH0]", normalizeOrigin(upperZone))
}

func TestNormalizeHostnameForOrigin_ZoneCase(t *testing.T) {
	assert.Equal(t, "fe80::1%ETH0", normalizeHostnameForOrigin("FE80::1%ETH0"))
	assert.Equal(t, "fe80::1%eth0", normalizeHostnameForOrigin("FE80::1%eth0"))
	assert.Equal(t, "example.com", normalizeHostnameForOrigin("EXAMPLE.COM"))
}

func TestKeenableEngine_Search_TrimsExcessResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var b strings.Builder
		b.WriteString(`{"results":[`)
		for i := 0; i < 5; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`{"title":"Result","url":"https://example.com","snippet":"desc"}`)
		}
		b.WriteString("]}")
		_, _ = w.Write([]byte(b.String()))
	}))
	defer server.Close()

	engine := NewKeenableEngine("kn_test_key", server.URL)
	resp, err := engine.Search(context.Background(), "query", 2)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, 2, resp.Count)
	require.Len(t, resp.Results, 2)
}

func TestKeenableEngine_Search_RejectsOversizeSuccessBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		padding := strings.Repeat("x", keenableMaxResponseBodyBytes+1)
		_, _ = w.Write([]byte(`{"results":[{"title":"big","url":"https://example.com","snippet":"` + padding + `"}]}`))
	}))
	defer server.Close()

	engine := NewKeenableEngine("kn_test_key", server.URL)
	resp, err := engine.Search(context.Background(), "query", 3)
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrWebSearchParseFailed)
}

func TestKeenableEngine_Search_OversizeErrorBodyKeepsStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(strings.Repeat("x", searchMaxErrorBodyBytes+1)))
	}))
	defer server.Close()

	engine := NewKeenableEngine("kn_test_key", server.URL)
	resp, err := engine.Search(context.Background(), "query", 3)
	assert.Nil(t, resp)
	require.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	assert.Contains(t, err.Error(), "HTTP 401")
}

func TestSearchProviderDescription(t *testing.T) {
	assert.Equal(t, "DuckDuckGo", SearchProviderDescription(nil))
	assert.Equal(t, "DuckDuckGo", SearchProviderDescription(&schema.AtmosConfiguration{}))

	google := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			WebSearch: schema.AIWebSearchSettings{
				GoogleAPIKey:   "key",
				GoogleCSEID:    "cx",
				KeenableAPIKey: "kn",
			},
		},
	}
	assert.Equal(t, "Google Custom Search", SearchProviderDescription(google))

	keenable := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			WebSearch: schema.AIWebSearchSettings{KeenableAPIKey: "kn"},
		},
	}
	assert.Equal(t, "Keenable Web Search", SearchProviderDescription(keenable))
}

func TestKeenableCheckRedirect_NormalizedSameOrigin(t *testing.T) {
	check := keenableCheckRedirect("https://api.keenable.ai/v1/search", true)

	equivalentReq, err := http.NewRequest(http.MethodPost, "HTTPS://API.KEENABLE.AI:443/v1/search/v2", http.NoBody)
	require.NoError(t, err)
	assert.NoError(t, check(equivalentReq, []*http.Request{{}}))

	differentPortReq, err := http.NewRequest(http.MethodPost, "https://api.keenable.ai:8443/v1/search", http.NoBody)
	require.NoError(t, err)
	err = check(differentPortReq, []*http.Request{{}})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	assert.Contains(t, err.Error(), "cross-origin redirect rejected")
}
