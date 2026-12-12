package installer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

func TestWriteResponseToCache(t *testing.T) {
	t.Parallel()

	t.Run("writes content to cache file", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cachePath := filepath.Join(tmpDir, "cached-file.txt")
		content := []byte("test content for caching")

		reader := bytes.NewReader(content)
		resultPath, err := writeResponseToCache(reader, cachePath)

		assert.NoError(t, err)
		assert.Equal(t, cachePath, resultPath)

		// Verify file was written correctly.
		data, err := os.ReadFile(cachePath)
		assert.NoError(t, err)
		assert.Equal(t, content, data)
	})

	t.Run("writes empty content", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cachePath := filepath.Join(tmpDir, "empty-file.txt")
		content := []byte("")

		reader := bytes.NewReader(content)
		resultPath, err := writeResponseToCache(reader, cachePath)

		assert.NoError(t, err)
		assert.Equal(t, cachePath, resultPath)

		// Verify empty file was created.
		data, err := os.ReadFile(cachePath)
		assert.NoError(t, err)
		assert.Empty(t, data)
	})

	t.Run("writes large content", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cachePath := filepath.Join(tmpDir, "large-file.bin")
		// Create 1MB of test data.
		content := bytes.Repeat([]byte("x"), 1024*1024)

		reader := bytes.NewReader(content)
		resultPath, err := writeResponseToCache(reader, cachePath)

		assert.NoError(t, err)
		assert.Equal(t, cachePath, resultPath)

		// Verify large file was written correctly.
		data, err := os.ReadFile(cachePath)
		assert.NoError(t, err)
		assert.Len(t, data, len(content))
	})

	t.Run("handles read error", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cachePath := filepath.Join(tmpDir, "error-file.txt")

		// Create a reader that errors.
		errReader := &errorReader{err: io.ErrUnexpectedEOF}
		_, err := writeResponseToCache(errReader, cachePath)

		assert.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrDownloadRetryable)
		assert.Contains(t, err.Error(), "failed to read response body")
	})
}

func TestWriteResponseToCacheWithProgress(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	cachePath := filepath.Join(tmpDir, "cached-file.txt")
	content := []byte("test content for progress")

	var updates [][2]int64
	_, err := writeResponseToCacheWithProgress(bytes.NewReader(content), cachePath, int64(len(content)), func(downloaded, total int64) {
		updates = append(updates, [2]int64{downloaded, total})
	})

	require.NoError(t, err)
	require.NotEmpty(t, updates)
	assert.Equal(t, [2]int64{0, int64(len(content))}, updates[0])
	assert.Equal(t, [2]int64{int64(len(content)), int64(len(content))}, updates[len(updates)-1])
}

func TestBuildDownloadError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
	}{
		{
			name:       "403 forbidden error",
			statusCode: http.StatusForbidden,
		},
		{
			name:       "401 unauthorized error",
			statusCode: http.StatusUnauthorized,
		},
		{
			name:       "500 internal server error",
			statusCode: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url := "https://github.com/owner/repo/releases/download/v1.0.0/tool.tar.gz"
			err := buildDownloadError(url, tt.statusCode)

			assert.Error(t, err)
			// The error wraps ErrDownloadFailed sentinel error.
			assert.ErrorIs(t, err, errUtils.ErrDownloadFailed)
			assert.Contains(t, err.Error(), url)
			assert.Contains(t, err.Error(), http.StatusText(tt.statusCode))
			// Non-404 errors should NOT include ErrHTTP404.
			assert.NotErrorIs(t, err, ErrHTTP404, "Only 404 should include ErrHTTP404")
		})
	}
}

func TestBuildDownloadRetryError_HTTPStatusIncludesUsefulContext(t *testing.T) {
	t.Parallel()

	url := "https://github.com/owner/repo/releases/download/v1.0.0/tool.tar.gz"
	lastErr := buildDownloadError(url, http.StatusServiceUnavailable)

	err := buildDownloadRetryError(url, downloadRetryMaxAttempts, lastErr)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrDownloadFailed)
	assert.Contains(t, err.Error(), "failed to download "+url)
	assert.Contains(t, err.Error(), "after 5 attempts")
	assert.Contains(t, err.Error(), "HTTP 503 Service Unavailable")
}

func TestBuildDownloadRetryError_RequestErrorIncludesUnderlyingCause(t *testing.T) {
	t.Parallel()

	url := "https://github.com/owner/repo/releases/download/v1.0.0/tool.tar.gz"
	lastErr := errors.Join(
		errUtils.ErrDownloadRetryable,
		&downloadRequestError{url: url, err: io.ErrUnexpectedEOF},
	)

	err := buildDownloadRetryError(url, downloadRetryMaxAttempts, lastErr)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrDownloadFailed)
	assert.Contains(t, err.Error(), "failed to download "+url)
	assert.Contains(t, err.Error(), "after 5 attempts")
	assert.Contains(t, err.Error(), "unexpected EOF")
}

func TestBuildDownloadError_404IncludesErrHTTP404(t *testing.T) {
	t.Parallel()

	// CRITICAL: This test prevents the 404 detection regression.
	// The version fallback mechanism depends on isHTTP404() detecting 404 errors.
	url := "https://example.com/asset.tar.gz"
	err := buildDownloadError(url, http.StatusNotFound)

	assert.Error(t, err)
	// Must include BOTH error sentinels for the fallback mechanism to work.
	assert.ErrorIs(t, err, ErrHTTP404, "404 errors must include ErrHTTP404 for version fallback")
	assert.ErrorIs(t, err, errUtils.ErrDownloadFailed, "404 errors must include ErrDownloadFailed")

	// Verify isHTTP404 correctly detects the error.
	assert.True(t, isHTTP404(err), "isHTTP404 must detect 404 errors from buildDownloadError")
}

func TestIsHTTP404(t *testing.T) {
	t.Parallel()

	t.Run("returns true for ErrHTTP404", func(t *testing.T) {
		t.Parallel()
		result := isHTTP404(ErrHTTP404)
		assert.True(t, result)
	})

	t.Run("returns false for other errors", func(t *testing.T) {
		t.Parallel()
		result := isHTTP404(ErrFileOperation)
		assert.False(t, result)
	})

	t.Run("returns false for nil error", func(t *testing.T) {
		t.Parallel()
		result := isHTTP404(nil)
		assert.False(t, result)
	})

	t.Run("returns true for wrapped ErrHTTP404", func(t *testing.T) {
		t.Parallel()
		wrappedErr := wrapError(ErrHTTP404, "wrapped error")
		result := isHTTP404(wrappedErr)
		assert.True(t, result)
	})
}

func TestIsVersionFallbackEligible(t *testing.T) {
	t.Parallel()

	t.Run("true for a 404", func(t *testing.T) {
		t.Parallel()
		assert.True(t, isVersionFallbackEligible(ErrHTTP404))
	})

	t.Run("true for a retry-exhausted transient error", func(t *testing.T) {
		t.Parallel()
		lastErr := buildDownloadError("https://example.com/asset.tar.gz", http.StatusServiceUnavailable)
		err := errors.Join(errUtils.ErrDownloadRetryable, buildDownloadRetryError("https://example.com/asset.tar.gz", downloadRetryMaxAttempts, lastErr))
		assert.True(t, isVersionFallbackEligible(err))
	})

	t.Run("false for a definitive non-retryable failure", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isVersionFallbackEligible(buildDownloadError("https://example.com/asset.tar.gz", http.StatusForbidden)))
	})

	t.Run("false for nil", func(t *testing.T) {
		t.Parallel()
		assert.False(t, isVersionFallbackEligible(nil))
	})
}

func TestDownloadAsset_CacheBehavior(t *testing.T) {
	t.Parallel()

	t.Run("uses cached file if exists", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		// Create a pre-cached file.
		cachedFilename := "already-cached.tar.gz"
		cachedPath := filepath.Join(cacheDir, cachedFilename)
		require.NoError(t, os.WriteFile(cachedPath, []byte("cached content"), 0o644))
		url := "https://github.com/owner/repo/releases/download/v1.0.0/" + cachedFilename
		require.NoError(t, os.WriteFile(cacheSourceURLPath(cachedPath), []byte(url+"\n"), 0o644))

		var progress [][2]int64
		installer := &Installer{
			cacheDir: cacheDir,
			downloadProgress: func(downloaded, total int64) {
				progress = append(progress, [2]int64{downloaded, total})
			},
		}

		result, err := installer.downloadAsset(context.Background(), url)
		assert.NoError(t, err)
		assert.Equal(t, cachedPath, result)
		assert.Equal(t, [][2]int64{{int64(len("cached content")), int64(len("cached content"))}}, progress)

		// Verify we got the cached content (not a download).
		content, err := os.ReadFile(result)
		assert.NoError(t, err)
		assert.Equal(t, "cached content", string(content))
	})

	t.Run("redownloads cached file if source URL metadata differs", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		cachedFilename := "asset.tar.gz"
		cachedPath := filepath.Join(cacheDir, cachedFilename)
		require.NoError(t, os.WriteFile(cachedPath, []byte("old content"), 0o644))
		require.NoError(t, os.WriteFile(cacheSourceURLPath(cachedPath), []byte("https://example.com/old/asset.tar.gz\n"), 0o644))

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("new content"))
		}))
		defer ts.Close()

		installer := &Installer{
			cacheDir: cacheDir,
		}

		url := ts.URL + "/" + cachedFilename
		result, err := installer.downloadAsset(context.Background(), url)
		require.NoError(t, err)
		assert.Equal(t, cachedPath, result)

		content, err := os.ReadFile(result)
		require.NoError(t, err)
		assert.Equal(t, "new content", string(content))

		sourceURL, err := os.ReadFile(cacheSourceURLPath(cachedPath))
		require.NoError(t, err)
		assert.Equal(t, url+"\n", string(sourceURL))
	})

	t.Run("redownloads cached file if source URL metadata is missing", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		cachedFilename := "asset.tar.gz"
		cachedPath := filepath.Join(cacheDir, cachedFilename)
		require.NoError(t, os.WriteFile(cachedPath, []byte("old content"), 0o644))

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("new content"))
		}))
		defer ts.Close()

		installer := &Installer{
			cacheDir: cacheDir,
		}

		url := ts.URL + "/" + cachedFilename
		result, err := installer.downloadAsset(context.Background(), url)
		require.NoError(t, err)
		assert.Equal(t, cachedPath, result)

		content, err := os.ReadFile(result)
		require.NoError(t, err)
		assert.Equal(t, "new content", string(content))
	})

	t.Run("creates cache directory if it doesn't exist", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "nonexistent", "deep", "cache")

		installer := &Installer{
			cacheDir: cacheDir,
		}

		// This will fail on the download (no server), but should create the dir.
		url := "://invalid/asset.tar.gz"
		_, _ = installer.downloadAsset(context.Background(), url)

		// Cache directory should have been created.
		info, err := os.Stat(cacheDir)
		assert.NoError(t, err)
		assert.True(t, info.IsDir())
	})
}

func TestDownloadToCache_RetriesTransientHTTPStatus(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt := attempts.Add(1)
		if attempt < 3 {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("asset content"))
	}))
	defer server.Close()

	cachePath := filepath.Join(t.TempDir(), "asset.zip")

	result, err := downloadToCache(server.URL+"/asset.zip", cachePath)

	require.NoError(t, err)
	assert.Equal(t, cachePath, result)
	assert.Equal(t, int32(3), attempts.Load())
	data, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	assert.Equal(t, "asset content", string(data))
}

func TestDownloadToCache_RetriesTransientResponseBodyError(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt := attempts.Add(1)
		if attempt < 3 {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("asset content"))
	}))
	defer server.Close()

	cachePath := filepath.Join(t.TempDir(), "asset.zip")

	result, err := downloadToCache(server.URL+"/asset.zip", cachePath)

	require.NoError(t, err)
	assert.Equal(t, cachePath, result)
	assert.Equal(t, int32(3), attempts.Load())
	data, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	assert.Equal(t, "asset content", string(data))
}

func TestDownloadToCache_DoesNotRetryNotFound(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	_, err := downloadToCache(server.URL+"/missing.zip", filepath.Join(t.TempDir(), "missing.zip"))

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrHTTP404)
	assert.Equal(t, int32(1), attempts.Load())
}

func TestDownloadAsset_FilenameExtraction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		url              string
		expectedFilename string
	}{
		{
			name:             "simple filename",
			url:              "https://example.com/file.tar.gz",
			expectedFilename: "file.tar.gz",
		},
		{
			name:             "deep path",
			url:              "https://github.com/owner/repo/releases/download/v1.0.0/tool-linux-amd64.tar.gz",
			expectedFilename: "tool-linux-amd64.tar.gz",
		},
		// Note: Query string test case removed - `?` is invalid in Windows filenames
		// and GitHub releases don't use query strings in asset URLs.
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			cacheDir := filepath.Join(tmpDir, "cache")
			require.NoError(t, os.MkdirAll(cacheDir, 0o755))

			// Pre-create the expected cached file.
			cachedPath := filepath.Join(cacheDir, tt.expectedFilename)
			require.NoError(t, os.WriteFile(cachedPath, []byte("cached"), 0o644))
			require.NoError(t, os.WriteFile(cacheSourceURLPath(cachedPath), []byte(tt.url+"\n"), 0o644))

			installer := &Installer{
				cacheDir: cacheDir,
			}

			result, err := installer.downloadAsset(context.Background(), tt.url)
			assert.NoError(t, err)
			assert.Equal(t, cachedPath, result)
		})
	}
}

// errorReader is a mock reader that always returns an error.
type errorReader struct {
	err error
}

func (r *errorReader) Read(_ []byte) (n int, err error) {
	return 0, r.err
}

// wrapError wraps an error with additional context.
func wrapError(err error, msg string) error {
	return &wrappedError{err: err, msg: msg}
}

type wrappedError struct {
	err error
	msg string
}

func (e *wrappedError) Error() string {
	return e.msg + ": " + e.err.Error()
}

func (e *wrappedError) Unwrap() error {
	return e.err
}

// TestTryFallbackVersion_ReturnsEffectiveVersion verifies that when the bare
// version 404s but the prefix-toggled version downloads, the fallback reports the
// EFFECTIVE (downloaded) version. Callers use it to render files[].src so
// extraction matches the archive's directory names (the root cause of #2744,
// nodejs/node, where the pinned "24.18.0" must resolve to "v24.18.0").
func TestTryFallbackVersion_ReturnsEffectiveVersion(t *testing.T) {
	t.Parallel()

	t.Run("adds v prefix and returns effective version", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "tool-v1.0.0.tar.gz") {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("archive-bytes"))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		inst := &Installer{cacheDir: t.TempDir()}
		// No VersionPrefix: {{.Version}} is used verbatim, so the fallback toggles
		// "1.0.0" -> "v1.0.0" (the standard "v" prefix).
		tool := &registry.Tool{
			Type:      "http",
			RepoOwner: "test",
			RepoName:  "tool",
			Asset:     ts.URL + "/tool-{{.Version}}.tar.gz",
		}

		result, err := inst.tryFallbackVersion(
			context.Background(), tool, "1.0.0", ts.URL+"/tool-1.0.0.tar.gz", ErrHTTP404,
		)
		require.NoError(t, err)
		assert.NotEmpty(t, result.assetPath)
		assert.Equal(t, ts.URL+"/tool-v1.0.0.tar.gz", result.effectiveURL)
		assert.Equal(t, "v1.0.0", result.effectiveVersion,
			"effective version must carry the prefix that actually downloaded")
	})
}

func TestBuildDownloadNotFoundError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		owner   string
		repo    string
		version string
		url1    string
		url2    string
	}{
		{
			name:    "basic tool",
			owner:   "hashicorp",
			repo:    "terraform",
			version: "1.5.0",
			url1:    "https://releases.hashicorp.com/terraform/1.5.0/terraform_1.5.0_darwin_arm64.zip",
			url2:    "https://releases.hashicorp.com/terraform/v1.5.0/terraform_v1.5.0_darwin_arm64.zip",
		},
		{
			name:    "github release tool",
			owner:   "kubernetes",
			repo:    "kubectl",
			version: "v1.28.0",
			url1:    "https://github.com/kubernetes/kubectl/releases/download/v1.28.0/kubectl_1.28.0_darwin_arm64.tar.gz",
			url2:    "https://github.com/kubernetes/kubectl/releases/download/1.28.0/kubectl_1.28.0_darwin_arm64.tar.gz",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := buildDownloadNotFoundError(tt.owner, tt.repo, tt.version, tt.url1, tt.url2)

			assert.Error(t, err)
			// Must include ErrHTTP404 for version fallback detection.
			assert.ErrorIs(t, err, ErrHTTP404)
			// Must include ErrDownloadFailed sentinel error.
			assert.ErrorIs(t, err, errUtils.ErrDownloadFailed)
			// Verify isHTTP404 detects this error.
			assert.True(t, isHTTP404(err), "isHTTP404 should detect error from buildDownloadNotFoundError")
		})
	}
}

func TestAddPlatformSpecificHints(t *testing.T) {
	t.Parallel()

	// Note: addPlatformSpecificHints uses runtime.GOOS and runtime.GOARCH,
	// so tests verify behavior on the current platform.
	t.Run("returns non-nil builder", func(t *testing.T) {
		t.Parallel()
		builder := errUtils.Build(errUtils.ErrDownloadFailed)
		// Call the function - it modifies the builder in place.
		addPlatformSpecificHints(builder)
		// Function should not panic and builder should still be valid.
		err := builder.Err()
		assert.NotNil(t, err)
	})
}

func TestBuildPlatformNotSupportedError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		platformErr *PlatformError
	}{
		{
			name: "basic platform error",
			platformErr: &PlatformError{
				Tool:          "hashicorp/terraform",
				CurrentEnv:    "darwin/arm64",
				SupportedEnvs: []string{"linux/amd64"},
				Hints:         []string{"This tool only supports: linux/amd64"},
			},
		},
		{
			name: "multiple hints",
			platformErr: &PlatformError{
				Tool:          "test/tool",
				CurrentEnv:    "windows/amd64",
				SupportedEnvs: []string{"darwin", "linux"},
				Hints: []string{
					"This tool only supports: darwin, linux",
					"Consider using WSL",
				},
			},
		},
		{
			name: "empty hints",
			platformErr: &PlatformError{
				Tool:          "org/repo",
				CurrentEnv:    "linux/arm64",
				SupportedEnvs: []string{"darwin/amd64"},
				Hints:         []string{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := buildPlatformNotSupportedError(tt.platformErr)

			assert.Error(t, err)
			// Must include ErrToolPlatformNotSupported sentinel error.
			assert.ErrorIs(t, err, errUtils.ErrToolPlatformNotSupported)
			// Error should not be nil.
			assert.NotNil(t, err)
		})
	}
}

// TestDownloadAssetWithVersionFallback tests the version fallback mechanism.
func TestDownloadAssetWithVersionFallback(t *testing.T) {
	t.Parallel()

	t.Run("succeeds on first attempt without fallback", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		// Pre-create the asset file to simulate a successful download.
		assetFile := filepath.Join(cacheDir, "tool_1.0.0_darwin_arm64.tar.gz")
		require.NoError(t, os.WriteFile(assetFile, []byte("asset data"), 0o644))
		url := "https://github.com/test/tool/releases/download/v1.0.0/tool_1.0.0_darwin_arm64.tar.gz"
		require.NoError(t, os.WriteFile(cacheSourceURLPath(assetFile), []byte(url+"\n"), 0o644))

		installer := &Installer{
			cacheDir: cacheDir,
		}

		tool := &registry.Tool{
			Type:          "github_release",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         "tool_{{.SemVer}}_{{.OS}}_{{.Arch}}.tar.gz",
			VersionPrefix: "v",
		}

		result, err := installer.downloadAssetWithVersionFallback(context.Background(), tool, "1.0.0", url)
		assert.NoError(t, err)
		assert.Equal(t, assetFile, result.assetPath)
		assert.Equal(t, url, result.effectiveURL)
		// First attempt succeeded, so the effective version is the requested one.
		assert.Equal(t, "1.0.0", result.effectiveVersion)
	})

	t.Run("returns non-404 errors without fallback", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer ts.Close()

		installer := &Installer{
			cacheDir: cacheDir,
		}

		tool := &registry.Tool{
			Type:          "github_release",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         "tool-{{.Version}}.tar.gz",
			VersionPrefix: "v",
		}

		_, err := installer.downloadAssetWithVersionFallback(context.Background(), tool, "1.0.0", ts.URL+"/asset.tar.gz")
		assert.Error(t, err)
		// Non-404 error should be returned directly, not trigger fallback.
		assert.NotErrorIs(t, err, ErrHTTP404)
	})

	t.Run("returns non-404 fallback errors directly", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "v1.0.0") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		installer := &Installer{
			cacheDir: cacheDir,
		}
		tool := &registry.Tool{
			Type:          "http",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         ts.URL + "/tool-{{.Version}}.tar.gz",
			VersionPrefix: "v",
		}

		_, err := installer.downloadAssetWithVersionFallback(context.Background(), tool, "1.0.0", ts.URL+"/tool-1.0.0.tar.gz")
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrHTTP404)
		assert.ErrorIs(t, err, errUtils.ErrDownloadFailed)
	})

	t.Run("falls back when the primary URL exhausts retries on 503s, not just on a clean 404", func(t *testing.T) {
		t.Parallel()
		// Reproduces the observed CI failure: a wrong version-prefix URL that returns 503
		// (instead of a clean 404) under load. The primary URL must exhaust its real retry
		// budget before the fallback engages, so this test is slow by nature (~15s).
		tmpDir := t.TempDir()
		cacheDir := filepath.Join(tmpDir, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		var primaryRequests atomic.Int32
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "v1.0.0") {
				w.Write([]byte("fallback asset data"))
				return
			}
			primaryRequests.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer ts.Close()

		installer := &Installer{
			cacheDir: cacheDir,
		}
		tool := &registry.Tool{
			Type:          "http",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         ts.URL + "/tool-{{.Version}}.tar.gz",
			VersionPrefix: "v",
		}

		result, err := installer.downloadAssetWithVersionFallback(context.Background(), tool, "1.0.0", ts.URL+"/tool-1.0.0.tar.gz")
		require.NoError(t, err)
		assert.Equal(t, "v1.0.0", result.effectiveVersion)
		assert.Contains(t, result.effectiveURL, "v1.0.0")
		// The fallback must only engage after the primary URL exhausts its real retry budget,
		// not after the first 503 — otherwise a regression that gives up early would still pass.
		assert.Equal(t, int32(downloadRetryMaxAttempts), primaryRequests.Load())
	})
}

// TestTryFallbackVersion tests the version prefix fallback logic.
func TestTryFallbackVersion(t *testing.T) {
	t.Parallel()

	t.Run("fallback builds alternative URL with prefix toggled", func(t *testing.T) {
		t.Parallel()
		var requestedPaths []string
		// Set up an HTTP server that records paths and returns 404.
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestedPaths = append(requestedPaths, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		inst := &Installer{
			cacheDir: t.TempDir(),
		}
		// Use "http" type so BuildAssetURL routes through our test server.
		// With {{.Version}} template, version "1.0.0" becomes "v1.0.0" (prefix added).
		tool := &registry.Tool{
			Type:          "http",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         ts.URL + "/tool-{{.Version}}.tar.gz",
			VersionPrefix: "v",
		}

		// Version "1.0.0" without prefix → fallback adds "v" → "v1.0.0".
		// BuildAssetURL with "v1.0.0" and prefix "v" → Version="v1.0.0" → /tool-v1.0.0.tar.gz.
		_, err := inst.tryFallbackVersion(context.Background(), tool, "1.0.0", ts.URL+"/tool-1.0.0.tar.gz", ErrHTTP404)
		assert.Error(t, err)
		// Verify the fallback URL was actually requested.
		assert.Contains(t, requestedPaths, "/tool-v1.0.0.tar.gz",
			"fallback should request URL with 'v' prefix added to version")
	})

	t.Run("fallback strips prefix when version has it", func(t *testing.T) {
		t.Parallel()
		var requestedPaths []string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestedPaths = append(requestedPaths, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		inst := &Installer{
			cacheDir: t.TempDir(),
		}
		// Use "http" type with {{.SemVer}} template so the prefix toggle is visible.
		// {{.SemVer}} produces the version without prefix.
		tool := &registry.Tool{
			Type:          "http",
			RepoOwner:     "test",
			RepoName:      "tool",
			Asset:         ts.URL + "/tool-{{.SemVer}}.tar.gz",
			VersionPrefix: "v",
		}

		// Version "v1.0.0" with prefix → fallback strips to "1.0.0".
		// Both produce SemVer="1.0.0", but the fallback IS attempted because
		// the version strings differ ("v1.0.0" != "1.0.0").
		_, err := inst.tryFallbackVersion(context.Background(), tool, "v1.0.0", ts.URL+"/tool-v1.0.0.tar.gz", ErrHTTP404)
		assert.Error(t, err)
		// Verify the fallback attempted the request (SemVer is "1.0.0" for both).
		assert.Contains(t, requestedPaths, "/tool-1.0.0.tar.gz",
			"fallback should request URL with prefix stripped via SemVer")
	})
}

func TestGetOSAndGetArch(t *testing.T) {
	t.Parallel()

	// These are simple wrappers around runtime.GOOS and runtime.GOARCH.
	t.Run("getOS returns current OS", func(t *testing.T) {
		t.Parallel()
		os := getOS()
		// Should return a non-empty string matching runtime.GOOS.
		assert.NotEmpty(t, os)
		// On any platform, it should be one of the common OS values.
		validOS := []string{"darwin", "linux", "windows", "freebsd", "netbsd", "openbsd"}
		found := false
		for _, v := range validOS {
			if os == v {
				found = true
				break
			}
		}
		assert.True(t, found, "getOS() returned unexpected value: %s", os)
	})

	t.Run("getArch returns current architecture", func(t *testing.T) {
		t.Parallel()
		arch := getArch()
		// Should return a non-empty string matching runtime.GOARCH.
		assert.NotEmpty(t, arch)
		// On any platform, it should be one of the common arch values.
		validArch := []string{"amd64", "arm64", "386", "arm", "ppc64", "ppc64le", "s390x", "riscv64"}
		found := false
		for _, v := range validArch {
			if arch == v {
				found = true
				break
			}
		}
		assert.True(t, found, "getArch() returned unexpected value: %s", arch)
	})
}
