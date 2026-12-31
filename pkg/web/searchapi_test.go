package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

const testSearchAPIKey = "test-searchapi-key"

// newTestSearchAPIEngine returns an engine that sends its requests to a local server.
func newTestSearchAPIEngine(t *testing.T, handler http.HandlerFunc) *SearchAPIEngine {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	engine := NewSearchAPIEngine(testSearchAPIKey)
	engine.baseURL = server.URL
	return engine
}

// respondSearchAPI answers every request with the given status and body.
func respondSearchAPI(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestSearchAPIEngine_Search_Request(t *testing.T) {
	var got *http.Request
	engine := newTestSearchAPIEngine(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = io.WriteString(w, `{"search_metadata":{"status":"Success"},"organic_results":[]}`)
	})

	_, err := engine.Search(context.Background(), "terraform & atmos", 5)
	require.NoError(t, err)

	assert.Equal(t, http.MethodGet, got.Method)
	assert.Equal(t, "Bearer "+testSearchAPIKey, got.Header.Get("Authorization"))
	assert.Equal(t, "google", got.URL.Query().Get("engine"))
	assert.Equal(t, "terraform & atmos", got.URL.Query().Get("q"))
	assert.NotContains(t, got.URL.String(), testSearchAPIKey)
}

func TestSearchAPIEngine_Search_KeepsOnlyTextFields(t *testing.T) {
	engine := newTestSearchAPIEngine(t, respondSearchAPI(http.StatusOK, `{
		"search_metadata": {"status": "Success"},
		"inline_images": [{"thumbnail": "data:image/png;base64,AAAA"}],
		"organic_results": [
			{"title": "Atmos", "link": "https://atmos.tools", "domain": "atmos.tools", "snippet": "Terraform orchestration.",
			 "favicon": "data:image/png;base64,BBBB", "thumbnail": "data:image/jpeg;base64,CCCC",
			 "rich": {"images": ["data:image/webp;base64,DDDD"]}},
			{"title": "Stacks", "link": "https://www.google.com/goto?url=abc", "link_token": "abc", "domain": "example.com", "snippet": "Guide."},
			{"title": "Unknown site", "link": "https://www.google.com/goto?url=def", "link_token": "def"},
			{"title": "No link"},
			{"link": "https://example.org/untitled"}
		]
	}`))

	resp, err := engine.Search(context.Background(), "atmos", 10)
	require.NoError(t, err)

	assert.Equal(t, &SearchResponse{
		Query: "atmos",
		Results: []SearchResult{
			{Title: "Atmos", URL: "https://atmos.tools", Description: "Terraform orchestration."},
			{Title: "Stacks (example.com)", URL: "https://www.google.com/goto?url=abc", Description: "Guide."},
			{Title: "Unknown site", URL: "https://www.google.com/goto?url=def"},
			{Title: "https://example.org/untitled", URL: "https://example.org/untitled"},
		},
		Count: 4,
	}, resp)
}

func TestSearchAPIEngine_Search_MaxResults(t *testing.T) {
	rows := strings.TrimSuffix(strings.Repeat(`{"title":"T","link":"https://example.com"},`, 12), ",")
	engine := newTestSearchAPIEngine(t, respondSearchAPI(http.StatusOK,
		`{"search_metadata":{"status":"Success"},"organic_results":[`+rows+`]}`))

	for requested, want := range map[int]int{0: DefaultMaxResults, 3: 3, 50: SearchAPIMaxResults} {
		resp, err := engine.Search(context.Background(), "atmos", requested)
		require.NoError(t, err)
		assert.Len(t, resp.Results, want)
		assert.Equal(t, want, resp.Count)
	}
}

func TestSearchAPIEngine_Search_NoResults(t *testing.T) {
	tests := map[string]string{
		"error text":     `{"search_metadata":{"status":"Success"},"error":"Google didn't return any results."}`,
		"missing list":   `{"search_metadata":{"status":"Success"}}`,
		"explicit empty": `{"search_metadata":{"status":"Success"},"organic_results":[]}`,
	}

	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			resp, err := newTestSearchAPIEngine(t, respondSearchAPI(http.StatusOK, body)).Search(context.Background(), "atmos", 5)
			require.NoError(t, err)
			assert.Zero(t, resp.Count)
			assert.Empty(t, resp.Results)
		})
	}
}

func TestSearchAPIEngine_Search_Errors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
		wantMsg string
	}{
		{"invalid key", http.StatusUnauthorized, `{"error":"BODY"}`, errUtils.ErrWebSearchFailed, "HTTP 401: check ai.web_search.searchapi_api_key"},
		{"rate limited", http.StatusTooManyRequests, `{"error":"BODY"}`, errUtils.ErrWebSearchFailed, "HTTP 429"},
		{"server error", http.StatusBadGateway, `BODY`, errUtils.ErrWebSearchFailed, "HTTP 502"},
		{"failed search", http.StatusOK, `{"search_metadata":{"status":"Success"},"error":"BODY","organic_results":[]}`, errUtils.ErrWebSearchFailed, "reported a failed search"},
		{"unfinished search", http.StatusOK, `{"search_metadata":{"status":"Processing"}}`, errUtils.ErrWebSearchFailed, "did not complete"},
		{"no metadata", http.StatusOK, `{"organic_results":[]}`, errUtils.ErrWebSearchFailed, "did not complete"},
		{"no usable row", http.StatusOK, `{"search_metadata":{"status":"Success"},"organic_results":[{"title":"T"}]}`, errUtils.ErrWebSearchParseFailed, "no result with a link"},
		{"malformed JSON", http.StatusOK, `<html>`, errUtils.ErrWebSearchParseFailed, ""},
		{"oversized body", http.StatusOK, strings.Repeat(" ", searchAPIMaxBodyBytes+1), errUtils.ErrWebSearchParseFailed, "exceeds"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := newTestSearchAPIEngine(t, respondSearchAPI(tt.status, tt.body)).Search(context.Background(), "atmos", 5)
			assert.Nil(t, resp)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.NotContains(t, err.Error(), "BODY")
			assert.NotContains(t, err.Error(), testSearchAPIKey)
		})
	}
}

func TestSearchAPIEngine_Search_DoesNotFollowRedirects(t *testing.T) {
	followed := false
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { followed = true }))
	defer other.Close()

	engine := newTestSearchAPIEngine(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})

	_, err := engine.Search(context.Background(), "atmos", 5)
	require.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	assert.Contains(t, err.Error(), "HTTP 307")
	assert.False(t, followed)
}

// roundTripFunc is an http.RoundTripper backed by a function.
type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSearchAPIEngine_Search_Timeout(t *testing.T) {
	assert.Equal(t, DefaultHTTPTimeout, NewSearchAPIEngine(testSearchAPIKey).client.Timeout)

	engine := NewSearchAPIEngine(testSearchAPIKey)
	engine.client.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})

	_, err := engine.Search(context.Background(), "private query", 5)
	require.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotContains(t, err.Error(), "private")
}

func TestSearchAPIEngine_Search_BodyReadError(t *testing.T) {
	engine := NewSearchAPIEngine(testSearchAPIKey)
	engine.client.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(&failingReader{})}, nil
	})

	_, err := engine.Search(context.Background(), "atmos", 5)
	require.ErrorIs(t, err, errUtils.ErrWebSearchFailed)
}

// failingReader fails on the first read, like a connection dropped in the middle of a response.
type failingReader struct{}

func (*failingReader) Read(_ []byte) (int, error) { return 0, errors.New("connection reset") }

func TestSearchAPIEngine_Search_Concurrent(t *testing.T) {
	engine := newTestSearchAPIEngine(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"search_metadata":{"status":"Success"},"organic_results":[{"title":"`+
			r.URL.Query().Get("q")+`","link":"https://example.com"}]}`)
	})

	var wg sync.WaitGroup
	for _, query := range []string{"first", "second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := engine.Search(context.Background(), query, 5)
			if assert.NoError(t, err) && assert.Len(t, resp.Results, 1) {
				assert.Equal(t, query, resp.Results[0].Title)
			}
		}()
	}
	wg.Wait()
}

func TestNewSearchEngine_SearchAPI(t *testing.T) {
	settings := schema.AIWebSearchSettings{SearchAPIKey: " " + testSearchAPIKey + "\n"}
	engine, ok := NewSearchEngine(&schema.AtmosConfiguration{AI: schema.AISettings{WebSearch: settings}}).(*SearchAPIEngine)
	require.True(t, ok, "Expected SearchAPIEngine type")
	assert.Equal(t, testSearchAPIKey, engine.apiKey)
	assert.Equal(t, SearchAPIBaseURL, engine.baseURL)

	// A blank key keeps the default engine.
	blank := schema.AIWebSearchSettings{SearchAPIKey: " "}
	assert.IsType(t, &DuckDuckGoEngine{}, NewSearchEngine(&schema.AtmosConfiguration{AI: schema.AISettings{WebSearch: blank}}))

	// A complete Google Custom Search configuration keeps precedence.
	settings.GoogleAPIKey, settings.GoogleCSEID = "google-key", "cse-id"
	assert.IsType(t, &GoogleEngine{}, NewSearchEngine(&schema.AtmosConfiguration{AI: schema.AISettings{WebSearch: settings}}))
}
