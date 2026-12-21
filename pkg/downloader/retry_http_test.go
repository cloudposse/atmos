package downloader

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/go-getter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	httpRetryBody = "complete module archive"
	// An edition pinned the day before the all-sources retry transition keeps Git-only retries.
	editionBeforeAllSourceRetry = "2026-12-13"
	editionWithAllSourceRetry   = "2026-12-14"
)

// flakyServer answers HEAD probes, then fails the first GET requests before serving the body.
type flakyServer struct {
	gets     atomic.Int32
	failures int32
	status   int
	// truncate, when set, makes each failing GET send a partial body instead of a status.
	truncate string
	// failedETag, when set, is sent as the ETag of each failing GET; the successful one has none.
	failedETag string
}

func (s *flakyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	if s.gets.Add(1) > s.failures {
		_, _ = w.Write([]byte(httpRetryBody))
		return
	}
	if s.failedETag != "" {
		w.Header().Set("ETag", s.failedETag)
		w.Header().Set("Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT")
	}
	if s.truncate != "" {
		// Declare more bytes than are sent, so the client sees the connection close mid-body.
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write([]byte(s.truncate))
		return
	}
	w.WriteHeader(s.status)
}

type httpRetryResult struct {
	err     error
	dest    string
	retries []int
	clock   *steppingClock
}

func fetchFromFlakyServer(t *testing.T, server *flakyServer, config *schema.RetryConfig, pin string) httpRetryResult {
	t.Helper()
	isolateDownloadEnv(t)
	ts := httptest.NewServer(server)
	t.Cleanup(ts.Close)

	result := httpRetryResult{dest: filepath.Join(t.TempDir(), "module.txt"), clock: newSteppingClock()}
	factory := &goGetterClientFactory{
		atmosConfig: &schema.AtmosConfiguration{Edition: pin},
		retryConfig: config,
		httpClient:  ts.Client(),
		retryClock:  result.clock,
		onRetry:     func(attempt int) { result.retries = append(result.retries, attempt) },
	}
	downloader := NewFileDownloader(factory).(ContextFileDownloader)
	_, result.err = downloader.FetchWithMetadataContext(t.Context(), ts.URL+"/module.txt", result.dest, ClientModeFile, 30*time.Second)
	return result
}

// TestHTTPDownloadReportsOnlyTheSuccessfulResponseHeaders verifies that the cache headers of a
// failed attempt are not returned with the bytes of a later, successful attempt.
func TestHTTPDownloadReportsOnlyTheSuccessfulResponseHeaders(t *testing.T) {
	isolateDownloadEnv(t)
	server := &flakyServer{failures: 1, status: http.StatusServiceUnavailable, failedETag: `"failed-attempt"`}
	ts := httptest.NewServer(server)
	t.Cleanup(ts.Close)
	factory := &goGetterClientFactory{
		atmosConfig: &schema.AtmosConfiguration{},
		retryConfig: constantRetry(3),
		httpClient:  ts.Client(),
		retryClock:  newSteppingClock(),
	}
	dest := filepath.Join(t.TempDir(), "module.txt")

	downloader := NewFileDownloader(factory).(ContextFileDownloader)
	metadata, err := downloader.FetchWithMetadataContext(t.Context(), ts.URL+"/module.txt", dest, ClientModeFile, 30*time.Second)

	require.NoError(t, err)
	assert.Equal(t, int32(2), server.gets.Load())
	assert.Equal(t, httpRetryBody, readFile(t, dest))
	assert.Empty(t, metadata.ETag)
	assert.Empty(t, metadata.LastModified)
}

func TestHTTPDownloadRetriesTransientStatuses(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := &flakyServer{failures: 2, status: status}
			result := fetchFromFlakyServer(t, server, constantRetry(3), "")

			require.NoError(t, result.err)
			assert.Equal(t, int32(3), server.gets.Load())
			assert.Equal(t, []int{2, 3}, result.retries)
			assert.Equal(t, httpRetryBody, readFile(t, result.dest))
		})
	}
}

func TestHTTPDownloadDoesNotRetryPermanentStatuses(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := &flakyServer{failures: 5, status: status}
			result := fetchFromFlakyServer(t, server, constantRetry(3), "")

			require.Error(t, result.err)
			assert.Equal(t, int32(1), server.gets.Load())
			assert.Empty(t, result.retries)
		})
	}
}

func TestHTTPDownloadHonorsMaxAttempts(t *testing.T) {
	server := &flakyServer{failures: 10, status: http.StatusServiceUnavailable}
	result := fetchFromFlakyServer(t, server, constantRetry(3), "")

	require.Error(t, result.err)
	assert.Contains(t, result.err.Error(), "max attempts (3) exceeded")
	assert.Equal(t, int32(3), server.gets.Load())
	assert.Equal(t, 2, result.clock.waitCount())
}

func TestHTTPDownloadStartsCleanAfterATruncatedBody(t *testing.T) {
	garbage := strings.Repeat("GARBAGE-", 8)
	require.Greater(t, len(garbage), len(httpRetryBody), "the partial body must outlast the real one to expose leftovers")
	server := &flakyServer{failures: 1, truncate: garbage}
	result := fetchFromFlakyServer(t, server, constantRetry(3), "")

	require.NoError(t, result.err)
	assert.Equal(t, int32(2), server.gets.Load())
	assert.Equal(t, httpRetryBody, readFile(t, result.dest), "no bytes from the failed attempt survive")
}

func TestHTTPDownloadWithoutRetryPolicyRunsOnce(t *testing.T) {
	server := &flakyServer{failures: 1, status: http.StatusServiceUnavailable}
	result := fetchFromFlakyServer(t, server, nil, "")

	require.Error(t, result.err)
	assert.Equal(t, int32(1), server.gets.Load())
}

func TestHTTPDownloadRetryFollowsEdition(t *testing.T) {
	t.Run("pinned before the transition keeps Git-only retries", func(t *testing.T) {
		server := &flakyServer{failures: 1, status: http.StatusServiceUnavailable}
		result := fetchFromFlakyServer(t, server, constantRetry(3), editionBeforeAllSourceRetry)

		require.Error(t, result.err)
		assert.Equal(t, int32(1), server.gets.Load())
	})

	t.Run("pinned on the transition retries every source", func(t *testing.T) {
		server := &flakyServer{failures: 1, status: http.StatusServiceUnavailable}
		result := fetchFromFlakyServer(t, server, constantRetry(3), editionWithAllSourceRetry)

		require.NoError(t, result.err)
		assert.Equal(t, int32(2), server.gets.Load())
	})

	t.Run("an invalid pin fails the download", func(t *testing.T) {
		server := &flakyServer{failures: 1, status: http.StatusServiceUnavailable}
		result := fetchFromFlakyServer(t, server, constantRetry(3), "not-an-edition")

		require.ErrorIs(t, result.err, edition.ErrInvalidEdition)
		assert.Zero(t, server.gets.Load())
	})
}

func TestApplySourceRetryWrapsOnlyRemoteNonGitGetters(t *testing.T) {
	isolateDownloadEnv(t)
	native := func() map[string]getter.Getter {
		return map[string]getter.Getter{
			"git":   &CustomGitGetter{},
			"file":  &getter.FileGetter{},
			"hg":    &getter.HgGetter{},
			"http":  &getter.HttpGetter{},
			"https": &getter.HttpGetter{},
			"s3":    &getter.S3Getter{},
			"gcs":   &getter.GCSGetter{},
			"oci":   &OCIGetter{},
		}
	}
	wrapped := func(getters map[string]getter.Getter) []string {
		var schemes []string
		for scheme, g := range getters {
			if _, ok := g.(*retryingGetter); ok {
				schemes = append(schemes, scheme)
			}
		}
		return schemes
	}

	cases := map[string]struct {
		config *schema.RetryConfig
		pin    string
		want   []string
	}{
		"retry policy":            {config: constantRetry(3), want: []string{"gcs", "hg", "http", "https", "oci", "s3"}},
		"no retry policy":         {config: nil},
		"single attempt":          {config: constantRetry(1)},
		"empty retry block":       {config: &schema.RetryConfig{}},
		"edition before the rule": {config: constantRetry(3), pin: editionBeforeAllSourceRetry},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			factory := &goGetterClientFactory{atmosConfig: &schema.AtmosConfiguration{Edition: tc.pin}, retryConfig: tc.config}
			getters := native()

			require.NoError(t, factory.applySourceRetry(t.Context(), getters, nil))
			assert.ElementsMatch(t, tc.want, wrapped(getters))
			assert.IsType(t, &CustomGitGetter{}, getters["git"], "Git keeps its own retry")
		})
	}

	t.Run("nil configuration selects the current behavior", func(t *testing.T) {
		factory := &goGetterClientFactory{retryConfig: constantRetry(3)}
		getters := native()

		require.NoError(t, factory.applySourceRetry(t.Context(), getters, nil))
		assert.Len(t, wrapped(getters), 6)
	})
}
