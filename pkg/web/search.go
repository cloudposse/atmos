package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/agent/base"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// DefaultHTTPTimeout is the default timeout for HTTP requests.
	DefaultHTTPTimeout = 30 * time.Second
	// DefaultMaxResults is the default maximum number of search results.
	DefaultMaxResults = 10
	// DuckDuckGoMaxResults is the maximum number of results for DuckDuckGo.
	DuckDuckGoMaxResults = 50
	// GoogleMaxResults is the maximum number of results for Google CSE API.
	GoogleMaxResults = 10
	// GoogleDefaultBaseURL is the Google Custom Search JSON API URL used when no base URL is configured.
	GoogleDefaultBaseURL = "https://www.googleapis.com/customsearch/v1"
	// KeenableMaxResults is the maximum number of results for Keenable Search API.
	KeenableMaxResults = 20
	// KeenableDefaultBaseURL is the Keenable Search API URL used when no base URL is configured.
	KeenableDefaultBaseURL = "https://api.keenable.ai/v1/search"
	// keenableMaxResponseBodyBytes limits Keenable success JSON payloads.
	keenableMaxResponseBodyBytes = 4 << 20 // 4 MiB
	// searchMaxErrorBodyBytes limits HTTP error bodies included in search error messages.
	searchMaxErrorBodyBytes = 64 * 1024 // 64 KiB
)

// SearchResult represents a single search result.
type SearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

// SearchResponse contains search results.
type SearchResponse struct {
	Query   string         `json:"query"`
	Results []SearchResult `json:"results"`
	Count   int            `json:"count"`
}

// SearchEngine represents a search engine implementation.
type SearchEngine interface {
	Search(ctx context.Context, query string, maxResults int) (*SearchResponse, error)
}

// DuckDuckGoEngine implements search using DuckDuckGo HTML.
type DuckDuckGoEngine struct {
	client *http.Client
}

// NewDuckDuckGoEngine creates a new DuckDuckGo search engine.
func NewDuckDuckGoEngine() *DuckDuckGoEngine {
	defer perf.Track(nil, "web.NewDuckDuckGoEngine")()

	return &DuckDuckGoEngine{
		client: &http.Client{
			Timeout: DefaultHTTPTimeout,
		},
	}
}

// Search performs a DuckDuckGo HTML search.
func (e *DuckDuckGoEngine) Search(ctx context.Context, query string, maxResults int) (*SearchResponse, error) {
	defer perf.Track(nil, "web.DuckDuckGoEngine.Search")()

	maxResults = normalizeMaxResults(maxResults, DefaultMaxResults, DuckDuckGoMaxResults)

	// Build search URL.
	searchURL := fmt.Sprintf("https://html.duckduckgo.com/html/?q=%s", url.QueryEscape(query))

	// Execute HTTP request and get document.
	doc, err := e.fetchAndParse(ctx, searchURL)
	if err != nil {
		return nil, err
	}

	// Extract results from HTML.
	results := extractDuckDuckGoResults(doc, maxResults)

	return &SearchResponse{
		Query:   query,
		Results: results,
		Count:   len(results),
	}, nil
}

// fetchAndParse performs HTTP request and parses HTML response.
func (e *DuckDuckGoEngine) fetchAndParse(ctx context.Context, searchURL string) (*goquery.Document, error) {
	// Create request.
	req, err := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}

	// Set headers to mimic browser.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Atmos/1.0; +https://atmos.tools)")

	// Execute request (URL is constructed from configured search engine base URL, not user input).
	resp, err := e.client.Do(req) //nolint:gosec // URL is built from trusted config, not user input.
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", errUtils.ErrWebSearchFailed, resp.StatusCode)
	}

	// Parse HTML.
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchParseFailed, err)
	}

	return doc, nil
}

// extractDuckDuckGoResults extracts search results from DuckDuckGo HTML.
func extractDuckDuckGoResults(doc *goquery.Document, maxResults int) []SearchResult {
	var results []SearchResult
	doc.Find(".result").Each(func(i int, s *goquery.Selection) {
		if len(results) >= maxResults {
			return
		}

		// Extract title and URL.
		titleLink := s.Find(".result__a")
		title := strings.TrimSpace(titleLink.Text())
		href, exists := titleLink.Attr("href")

		// Extract description.
		description := strings.TrimSpace(s.Find(".result__snippet").Text())

		if exists && title != "" {
			// Parse DuckDuckGo redirect URL to get actual URL.
			actualURL := parseDuckDuckGoURL(href)

			results = append(results, SearchResult{
				Title:       title,
				URL:         actualURL,
				Description: description,
			})
		}
	})

	return results
}

// parseDuckDuckGoURL extracts the actual URL from DuckDuckGo's redirect URL.
func parseDuckDuckGoURL(ddgURL string) string {
	// DuckDuckGo uses URLs like: //duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com
	parsedURL, err := url.Parse(ddgURL)
	if err != nil {
		return ddgURL
	}

	// Get the uddg parameter which contains the actual URL.
	if uddg := parsedURL.Query().Get("uddg"); uddg != "" {
		return uddg
	}

	return ddgURL
}

// wrapSearchError wraps an error with a search-related error.
func wrapSearchError(baseErr, err error) error {
	return fmt.Errorf("%w: %w", baseErr, err)
}

// GoogleEngine implements search using Google Custom Search API.
type GoogleEngine struct {
	client  *http.Client
	apiKey  string
	cseID   string
	baseURL string
}

// NewGoogleEngine creates a new Google Custom Search engine.
// An empty baseURL uses GoogleDefaultBaseURL.
func NewGoogleEngine(apiKey, cseID, baseURL string) *GoogleEngine {
	defer perf.Track(nil, "web.NewGoogleEngine")()

	if baseURL == "" {
		baseURL = GoogleDefaultBaseURL
	}

	return &GoogleEngine{
		client: &http.Client{
			Timeout:       DefaultHTTPTimeout,
			CheckRedirect: googleCheckRedirect(apiKey != ""),
		},
		apiKey:  apiKey,
		cseID:   cseID,
		baseURL: baseURL,
	}
}

// googleMaxRedirects is the redirect limit of Go's default client policy.
const googleMaxRedirects = 10

// googleCheckRedirect applies the endpoint check to every redirect target, because a redirect keeps
// the query string and the API key travels in it. The target is checked without its query so the
// key never reaches an error message.
func googleCheckRedirect(hasAPIKey bool) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= googleMaxRedirects {
			return fmt.Errorf("%w: stopped after %d redirects", errUtils.ErrWebSearchFailed, googleMaxRedirects)
		}
		target := url.URL{Scheme: req.URL.Scheme, Host: req.URL.Host, Path: req.URL.Path}
		return base.ValidateProviderBaseURL(target.String(), hasAPIKey)
	}
}

// Search performs a Google Custom Search.
func (e *GoogleEngine) Search(ctx context.Context, query string, maxResults int) (*SearchResponse, error) {
	defer perf.Track(nil, "web.GoogleEngine.Search")()

	maxResults = normalizeMaxResults(maxResults, DefaultMaxResults, GoogleMaxResults)

	// The API key travels in the query string, so refuse cleartext http to a non-loopback host.
	if err := base.ValidateProviderBaseURL(e.baseURL, e.apiKey != ""); err != nil {
		return nil, err
	}

	// Build API URL.
	apiURL, err := buildGoogleAPIURL(e.baseURL, e.apiKey, e.cseID, query, maxResults)
	if err != nil {
		return nil, err
	}

	// Execute API request and parse response.
	items, err := e.fetchGoogleResults(ctx, apiURL)
	if err != nil {
		return nil, err
	}

	// Convert to SearchResults.
	results := convertGoogleResults(items)

	return &SearchResponse{
		Query:   query,
		Results: results,
		Count:   len(results),
	}, nil
}

// buildGoogleAPIURL constructs the Google Custom Search API URL.
// Query parameters already present in baseURL are kept, and key, cx, q and num are set on top of them.
func buildGoogleAPIURL(baseURL, apiKey, cseID, query string, maxResults int) (string, error) {
	if baseURL == "" {
		baseURL = GoogleDefaultBaseURL
	}

	if strings.Contains(baseURL, "#") {
		return "", fmt.Errorf("%w: google_base_url must not contain a fragment", errUtils.ErrWebSearchFailed)
	}

	endpoint, err := url.Parse(baseURL)
	if err != nil {
		return "", wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	endpoint.RawPath = strings.TrimRight(endpoint.RawPath, "/")

	values := endpoint.Query()
	values.Set("key", apiKey)
	values.Set("cx", cseID)
	values.Set("q", query)
	values.Set("num", strconv.Itoa(maxResults))
	endpoint.RawQuery = values.Encode()

	return endpoint.String(), nil
}

// searchRequestError keeps the API key out of a failed request's error. A *url.Error prints the
// request URL, and its cause can quote a malformed Location header, which can carry the query.
// Only causes whose text holds no query are kept: the redirect check's own errors, a cancelled
// or expired context, and network errors, which name only the host. Any other cause is reduced
// to the failed operation.
func searchRequestError(err error) error {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	cause := urlErr.Err
	var netErr *net.OpError
	switch {
	case errors.Is(cause, errUtils.ErrAIInsecureBaseURL), errors.Is(cause, errUtils.ErrWebSearchFailed):
		return wrapSearchError(errUtils.ErrWebSearchFailed, cause)
	case errors.Is(cause, context.Canceled), errors.Is(cause, context.DeadlineExceeded):
		return fmt.Errorf("%w: %s request failed: %w", errUtils.ErrWebSearchFailed, urlErr.Op, cause)
	case errors.As(cause, &netErr):
		return wrapSearchError(errUtils.ErrWebSearchFailed, netErr)
	default:
		return fmt.Errorf("%w: %s request failed", errUtils.ErrWebSearchFailed, urlErr.Op)
	}
}

// fetchGoogleResults performs the API request and returns the items.
func (e *GoogleEngine) fetchGoogleResults(ctx context.Context, apiURL string) ([]googleItem, error) {
	// Create request.
	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}

	// Execute request (URL is constructed from configured search engine base URL, not user input).
	resp, err := e.client.Do(req) //nolint:gosec // URL is built from trusted config, not user input.
	if err != nil {
		return nil, searchRequestError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%w: HTTP %d: %s", errUtils.ErrWebSearchFailed, resp.StatusCode, string(body))
	}

	// Parse JSON response.
	var apiResp struct {
		Items []googleItem `json:"items"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchParseFailed, err)
	}

	return apiResp.Items, nil
}

// googleItem represents a single item from Google Custom Search API.
type googleItem struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Snippet string `json:"snippet"`
}

// convertGoogleResults converts Google API items to SearchResults.
func convertGoogleResults(items []googleItem) []SearchResult {
	results := make([]SearchResult, 0, len(items))
	for _, item := range items {
		results = append(results, SearchResult{
			Title:       item.Title,
			URL:         item.Link,
			Description: item.Snippet,
		})
	}
	return results
}

// normalizeMaxResults ensures maxResults is within valid bounds.
func normalizeMaxResults(maxResults, defaultMax, absoluteMax int) int {
	if maxResults <= 0 {
		return defaultMax
	}
	if maxResults > absoluteMax {
		return absoluteMax
	}
	return maxResults
}

// KeenableEngine implements search using the Keenable Web Search API.
type KeenableEngine struct {
	client  *http.Client
	apiKey  string
	baseURL string
}

// NewKeenableEngine creates a new Keenable search engine.
// An empty baseURL uses KeenableDefaultBaseURL.
func NewKeenableEngine(apiKey, baseURL string) *KeenableEngine {
	defer perf.Track(nil, "web.NewKeenableEngine")()

	if baseURL == "" {
		baseURL = KeenableDefaultBaseURL
	}

	return &KeenableEngine{
		client: &http.Client{
			Timeout:       DefaultHTTPTimeout,
			CheckRedirect: keenableCheckRedirect(baseURL, apiKey != ""),
		},
		apiKey:  apiKey,
		baseURL: baseURL,
	}
}

// normalizeOrigin returns a canonical scheme://host[:port] origin for comparison,
// lowercasing scheme and hostname and stripping default ports (80 for http, 443 for https).
func normalizeOrigin(u *url.URL) string {
	if u == nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := normalizeHostnameForOrigin(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]"
	}
	return scheme + "://" + host
}

// normalizeHostnameForOrigin lowercases hostnames for comparison but preserves IPv6 zone identifier case.
func normalizeHostnameForOrigin(hostname string) string {
	if hostname == "" {
		return ""
	}
	zoneIdx := strings.LastIndex(hostname, "%")
	if zoneIdx < 0 {
		return strings.ToLower(hostname)
	}
	return strings.ToLower(hostname[:zoneIdx]) + hostname[zoneIdx:]
}

// keenableCheckRedirect validates redirect targets and rejects cross-origin redirects
// when an API key is configured, because Go copies the X-API-Key header on redirects.
func keenableCheckRedirect(configuredBaseURL string, hasAPIKey bool) func(req *http.Request, via []*http.Request) error {
	var allowedOrigin string
	if hasAPIKey {
		if endpoint, err := url.Parse(configuredBaseURL); err == nil {
			allowedOrigin = normalizeOrigin(endpoint)
		}
	}
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= googleMaxRedirects {
			return fmt.Errorf("%w: stopped after %d redirects", errUtils.ErrWebSearchFailed, googleMaxRedirects)
		}
		target := url.URL{Scheme: req.URL.Scheme, Host: req.URL.Host, Path: req.URL.Path}
		if err := base.ValidateProviderBaseURL(target.String(), hasAPIKey); err != nil {
			return err
		}
		if allowedOrigin != "" && normalizeOrigin(req.URL) != allowedOrigin {
			return fmt.Errorf("%w: cross-origin redirect rejected", errUtils.ErrWebSearchFailed)
		}
		return nil
	}
}

// keenableResult represents a single item from Keenable Search API.
type keenableResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// Search performs a Keenable web search.
func (e *KeenableEngine) Search(ctx context.Context, query string, maxResults int) (*SearchResponse, error) {
	defer perf.Track(nil, "web.KeenableEngine.Search")()

	maxResults = normalizeMaxResults(maxResults, DefaultMaxResults, KeenableMaxResults)

	baseURL, err := resolveKeenableBaseURL(e.baseURL)
	if err != nil {
		return nil, err
	}
	if err := base.ValidateProviderBaseURL(baseURL, e.apiKey != ""); err != nil {
		return nil, err
	}

	items, err := e.fetchKeenableResults(ctx, baseURL, query, maxResults)
	if err != nil {
		return nil, err
	}

	return &SearchResponse{
		Query:   query,
		Results: convertKeenableResults(items),
		Count:   len(items),
	}, nil
}

func resolveKeenableBaseURL(baseURL string) (string, error) {
	if baseURL == "" {
		baseURL = KeenableDefaultBaseURL
	}
	if strings.Contains(baseURL, "#") {
		return "", fmt.Errorf("%w: keenable_base_url must not contain a fragment", errUtils.ErrWebSearchFailed)
	}
	return baseURL, nil
}

func (e *KeenableEngine) fetchKeenableResults(ctx context.Context, baseURL, query string, maxResults int) ([]keenableResult, error) {
	payload, err := json.Marshal(struct {
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
	}{
		Query:      query,
		MaxResults: maxResults,
	})
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL, bytes.NewReader(payload))
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchFailed, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", e.apiKey)

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, searchRequestError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, err := readLimitedSearchBody(resp.Body, searchMaxErrorBodyBytes)
		if err != nil {
			return nil, fmt.Errorf("%w: HTTP %d: %w", errUtils.ErrWebSearchFailed, resp.StatusCode, err)
		}
		return nil, fmt.Errorf("%w: HTTP %d: %s", errUtils.ErrWebSearchFailed, resp.StatusCode, string(body))
	}

	body, err := readLimitedSearchBody(resp.Body, keenableMaxResponseBodyBytes)
	if err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchParseFailed, err)
	}

	var apiResp struct {
		Results []keenableResult `json:"results"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, wrapSearchError(errUtils.ErrWebSearchParseFailed, err)
	}
	return trimKeenableResults(apiResp.Results, maxResults), nil
}

func trimKeenableResults(items []keenableResult, maxResults int) []keenableResult {
	if len(items) <= maxResults {
		return items
	}
	return items[:maxResults]
}

func readLimitedSearchBody(body io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, int64(limit+1)))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%w: response body exceeds %d bytes", errUtils.ErrWebSearchParseFailed, limit)
	}
	return data, nil
}

func convertKeenableResults(items []keenableResult) []SearchResult {
	results := make([]SearchResult, 0, len(items))
	for _, item := range items {
		results = append(results, SearchResult{
			Title:       item.Title,
			URL:         item.URL,
			Description: item.Snippet,
		})
	}
	return results
}

// NewSearchEngine creates a search engine based on configuration.
func NewSearchEngine(atmosConfig *schema.AtmosConfiguration) SearchEngine {
	defer perf.Track(atmosConfig, "web.NewSearchEngine")()

	// Check for Google Custom Search configuration.
	if atmosConfig != nil &&
		atmosConfig.AI.WebSearch.GoogleAPIKey != "" &&
		atmosConfig.AI.WebSearch.GoogleCSEID != "" {
		return NewGoogleEngine(
			atmosConfig.AI.WebSearch.GoogleAPIKey,
			atmosConfig.AI.WebSearch.GoogleCSEID,
			atmosConfig.AI.WebSearch.GoogleBaseURL,
		)
	}

	// Check for Keenable Web Search configuration (opt-in Google CSE replacement).
	if atmosConfig != nil && atmosConfig.AI.WebSearch.KeenableAPIKey != "" {
		return NewKeenableEngine(
			atmosConfig.AI.WebSearch.KeenableAPIKey,
			atmosConfig.AI.WebSearch.KeenableBaseURL,
		)
	}

	// Default to DuckDuckGo (no API key required).
	return NewDuckDuckGoEngine()
}

// SearchProviderDescription returns the human-readable web search backend for the given configuration.
func SearchProviderDescription(atmosConfig *schema.AtmosConfiguration) string {
	if atmosConfig != nil &&
		atmosConfig.AI.WebSearch.GoogleAPIKey != "" &&
		atmosConfig.AI.WebSearch.GoogleCSEID != "" {
		return "Google Custom Search"
	}
	if atmosConfig != nil && atmosConfig.AI.WebSearch.KeenableAPIKey != "" {
		return "Keenable Web Search"
	}
	return "DuckDuckGo"
}
