package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// SearchAPIMaxResults is the maximum number of results for SearchApi, which returns one Google page per request.
	SearchAPIMaxResults = 10
	// SearchAPIBaseURL is the SearchApi search endpoint.
	SearchAPIBaseURL = "https://www.searchapi.io/api/v1/search"

	// Upper bound of a successful response body, 8 MiB.
	searchAPIMaxBodyBytes = 8 << 20
	// Status of a completed search in search_metadata.
	searchAPIStatusSuccess = "Success"
	// Error text of a completed search without matches, which arrives with HTTP 200.
	searchAPINoResults = "Google didn't return any results."
)

// SearchAPIEngine implements Google web search using SearchApi (https://www.searchapi.io).
type SearchAPIEngine struct {
	client  *http.Client
	apiKey  string
	baseURL string
}

// NewSearchAPIEngine creates a new SearchApi search engine.
func NewSearchAPIEngine(apiKey string) *SearchAPIEngine {
	defer perf.Track(nil, "web.NewSearchAPIEngine")()

	return &SearchAPIEngine{
		client: &http.Client{
			Timeout: DefaultHTTPTimeout,
			// The endpoint is fixed and does not redirect. Refusing to follow one keeps the API key on it.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		apiKey:  strings.TrimSpace(apiKey),
		baseURL: SearchAPIBaseURL,
	}
}

// Search performs a Google web search through SearchApi.
func (e *SearchAPIEngine) Search(ctx context.Context, query string, maxResults int) (*SearchResponse, error) {
	defer perf.Track(nil, "web.SearchAPIEngine.Search")()

	maxResults = normalizeMaxResults(maxResults, DefaultMaxResults, SearchAPIMaxResults)

	body, err := e.fetch(ctx, query)
	if err != nil {
		return nil, err
	}

	items, err := parseSearchAPIResponse(body)
	if err != nil {
		return nil, err
	}

	results := convertSearchAPIResults(items, maxResults)
	if len(items) > 0 && len(results) == 0 {
		return nil, fmt.Errorf("%w: SearchApi returned no result with a link", errUtils.ErrWebSearchParseFailed)
	}

	return &SearchResponse{
		Query:   query,
		Results: results,
		Count:   len(results),
	}, nil
}

// fetch performs the API request and returns the response body.
func (e *SearchAPIEngine) fetch(ctx context.Context, query string) ([]byte, error) {
	values := url.Values{}
	values.Set("engine", "google")
	values.Set("q", query)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"?"+values.Encode(), http.NoBody)
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.apiKey)

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, searchRequestError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, searchAPIStatusError(resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, searchAPIMaxBodyBytes+1))
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	if len(body) > searchAPIMaxBodyBytes {
		return nil, fmt.Errorf("%w: SearchApi response exceeds %d bytes", errUtils.ErrWebSearchParseFailed, searchAPIMaxBodyBytes)
	}

	return body, nil
}

// searchAPIStatusError describes a failed request without quoting the response body.
func searchAPIStatusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: SearchApi HTTP %d: check ai.web_search.searchapi_api_key", errUtils.ErrWebSearchFailed, status)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: SearchApi HTTP %d: request limit reached", errUtils.ErrWebSearchFailed, status)
	default:
		return fmt.Errorf("%w: SearchApi HTTP %d", errUtils.ErrWebSearchFailed, status)
	}
}

// searchAPIItem holds the text fields of an organic result. The other fields, which include
// base64 favicons and thumbnails, are not decoded.
type searchAPIItem struct {
	Title     string `json:"title"`
	Link      string `json:"link"`
	LinkToken string `json:"link_token"`
	Domain    string `json:"domain"`
	Snippet   string `json:"snippet"`
}

// parseSearchAPIResponse returns the organic results of a completed search. A search that ran
// and matched nothing is empty, and any other answer without results is an error.
func parseSearchAPIResponse(body []byte) ([]searchAPIItem, error) {
	var apiResp struct {
		Metadata struct {
			Status string `json:"status"`
		} `json:"search_metadata"`
		Error          string          `json:"error"`
		OrganicResults []searchAPIItem `json:"organic_results"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchParseFailed, err)
	}

	switch {
	case apiResp.Error == searchAPINoResults:
		return nil, nil
	case apiResp.Error != "":
		return nil, fmt.Errorf("%w: SearchApi reported a failed search", errUtils.ErrWebSearchFailed)
	case apiResp.Metadata.Status != searchAPIStatusSuccess:
		return nil, fmt.Errorf("%w: SearchApi did not complete the search", errUtils.ErrWebSearchFailed)
	}

	return apiResp.OrganicResults, nil
}

// convertSearchAPIResults converts up to maxResults organic results to SearchResults, skipping
// those without a link.
func convertSearchAPIResults(items []searchAPIItem, maxResults int) []SearchResult {
	results := make([]SearchResult, 0, maxResults)
	for i := range items {
		if len(results) == maxResults {
			break
		}
		if items[i].Link == "" {
			continue
		}
		results = append(results, SearchResult{
			Title:       searchAPITitle(&items[i]),
			URL:         items[i].Link,
			Description: items[i].Snippet,
		})
	}
	return results
}

// searchAPITitle returns the title of a result, or its link when Google gives no title. Google
// returns some links as google.com/goto redirects, marked by a link token, so those titles
// name the destination site.
func searchAPITitle(item *searchAPIItem) string {
	title := item.Title
	if title == "" {
		title = item.Link
	}
	if item.LinkToken != "" && item.Domain != "" {
		title = fmt.Sprintf("%s (%s)", title, item.Domain)
	}
	return title
}
