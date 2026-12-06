package step

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guard for the http step fields these tests exercise.
var _ = schema.WorkflowStep{ResponseFile: "", Checksum: "", Check: nil}

func sha256Checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// payloadServer serves body with the given status and counts requests.
func payloadServer(t *testing.T, status int, body []byte, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server
}

// truncatingServer promises more bytes than it sends, then drops the connection mid-body.
func truncatingServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	return server
}

// requireOnlyEntries asserts that dir holds exactly the named entries, so no temporary file leaked.
func requireOnlyEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	assert.ElementsMatch(t, names, got)
}

func executeHTTP(t *testing.T, step *schema.WorkflowStep) (*StepResult, error) {
	t.Helper()
	if step.Type == "" {
		step.Type = "http"
	}
	if step.Name == "" {
		step.Name = "download"
	}
	return mustGetHTTPHandler(t).Execute(context.Background(), step, NewVariables())
}

func TestHTTPHandler_InMemoryLimit(t *testing.T) {
	t.Parallel()

	t.Run("small injected limit", func(t *testing.T) {
		t.Parallel()
		server := payloadServer(t, http.StatusOK, []byte("123456789"), nil)
		plan := &httpPlan{req: &httpRequest{method: http.MethodGet, url: server.URL}, expect: &httpExpect{}, limit: 8}
		result, err := performHTTPRequest(context.Background(), newHTTPClient(), plan)
		var httpErr *httpError
		require.ErrorAs(t, err, &httpErr)
		assert.Equal(t, reasonTooLarge, httpErr.reason)
		assert.Equal(t, http.StatusOK, result.Metadata[metaStatusCode])
		assert.Empty(t, result.Value)

		plan.limit = 9
		result, err = performHTTPRequest(context.Background(), newHTTPClient(), plan)
		require.NoError(t, err)
		assert.Equal(t, "123456789", result.Value)
	})

	t.Run("body at the limit succeeds", func(t *testing.T) {
		t.Parallel()
		body := bytes.Repeat([]byte("a"), int(httpMaxResponseBodyBytes))
		result, err := executeHTTP(t, &schema.WorkflowStep{URL: payloadServer(t, http.StatusOK, body, nil).URL})
		require.NoError(t, err)
		assert.Len(t, result.Value, int(httpMaxResponseBodyBytes))
	})

	t.Run("body over the limit fails and is not retried", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		body := bytes.Repeat([]byte("a"), int(httpMaxResponseBodyBytes)+1)
		server := payloadServer(t, http.StatusServiceUnavailable, body, &calls)
		_, err := executeHTTP(t, &schema.WorkflowStep{URL: server.URL, Retry: fastRetry(t, 3)})
		require.ErrorIs(t, err, errUtils.ErrHTTPStepResponseTooLarge)
		assert.Contains(t, errUtils.AllHints(err), "Set `response_file` to stream large responses to disk")
		assert.EqualValues(t, 1, calls.Load())
	})
}

func TestHTTPHandler_ResponseFileStreamsLargeBody(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("0123456789abcdef"), int(httpMaxResponseBodyBytes)/16+64)
	dir := t.TempDir()
	server := payloadServer(t, http.StatusOK, body, nil)

	result, err := executeHTTP(t, &schema.WorkflowStep{
		URL: server.URL, ResponseFile: "k3s", WorkingDirectory: dir, Checksum: sha256Checksum(body),
	})
	require.NoError(t, err)

	destination := filepath.Join(dir, "k3s")
	assert.Empty(t, result.Value)
	assert.Equal(t, destination, result.Metadata[metaResponseFile])
	assert.Equal(t, int64(len(body)), result.Metadata[metaBytes])
	written, err := os.ReadFile(destination)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(body, written), "streamed file must match the response body")
	requireOnlyEntries(t, dir, "k3s")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(destination)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestHTTPHandler_ResponseFileChecksumAlgorithms(t *testing.T) {
	t.Parallel()
	body := []byte("release binary")
	sum512 := sha512.Sum512(body)
	for name, checksum := range map[string]string{
		"sha256":          sha256Checksum(body),
		"sha512 in upper": "SHA512:" + strings.ToUpper(hex.EncodeToString(sum512[:])),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			destination := filepath.Join(t.TempDir(), "release.bin")
			_, err := executeHTTP(t, &schema.WorkflowStep{URL: payloadServer(t, http.StatusOK, body, nil).URL, ResponseFile: destination, Checksum: checksum})
			require.NoError(t, err)
			written, err := os.ReadFile(destination)
			require.NoError(t, err)
			assert.Equal(t, body, written)
		})
	}
}

func TestHTTPHandler_ResponseFileFailuresKeepDestination(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		server   func(t *testing.T) *httptest.Server
		checksum string
		wantErr  error
		value    string
	}{
		{"non-2xx status", func(t *testing.T) *httptest.Server {
			return payloadServer(t, http.StatusNotFound, []byte(`{"error":"missing"}`), nil)
		}, "", errUtils.ErrHTTPStepUnexpectedStatus, `{"error":"missing"}`},
		{"checksum mismatch", func(t *testing.T) *httptest.Server {
			return payloadServer(t, http.StatusOK, []byte("tampered"), nil)
		}, sha256Checksum([]byte("original")), errUtils.ErrHTTPStepChecksumMismatch, ""},
		{"connection closed mid-body", truncatingServer, "", errUtils.ErrHTTPStepRequestFailed, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			destination := filepath.Join(dir, "artifact")
			require.NoError(t, os.WriteFile(destination, []byte("previous"), 0o600))

			result, err := executeHTTP(t, &schema.WorkflowStep{URL: tc.server(t).URL, ResponseFile: destination, Checksum: tc.checksum})
			require.ErrorIs(t, err, tc.wantErr)
			if tc.value != "" {
				require.NotNil(t, result)
				assert.Equal(t, tc.value, result.Value)
				assert.NotContains(t, result.Metadata, metaResponseFile)
			}
			kept, readErr := os.ReadFile(destination)
			require.NoError(t, readErr)
			assert.Equal(t, "previous", string(kept))
			requireOnlyEntries(t, dir, "artifact")
		})
	}
}

func TestHTTPHandler_ChecksumMismatchRetryRule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method   string
		attempts int32
	}{{http.MethodGet, 3}, {http.MethodPost, 1}} {
		t.Run(tc.method, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			server := payloadServer(t, http.StatusOK, []byte("tampered"), &calls)
			_, err := executeHTTP(t, &schema.WorkflowStep{
				URL: server.URL, Method: tc.method, Retry: fastRetry(t, 3),
				ResponseFile: filepath.Join(t.TempDir(), "out"), Checksum: sha256Checksum([]byte("original")),
			})
			require.ErrorIs(t, err, errUtils.ErrHTTPStepChecksumMismatch)
			assert.Equal(t, tc.attempts, calls.Load())
		})
	}
}

func TestHTTPHandler_ValidateResponseFile(t *testing.T) {
	t.Parallel()
	digest := sha256Checksum([]byte("x"))
	for _, tc := range []struct {
		name    string
		step    schema.WorkflowStep
		wantErr []error
	}{
		{"checksum without response_file", schema.WorkflowStep{Checksum: digest}, []error{errUtils.ErrHTTPStepChecksumRequiresFile}},
		{"checksum without algorithm", schema.WorkflowStep{ResponseFile: "out", Checksum: strings.TrimPrefix(digest, "sha256:")}, []error{errUtils.ErrHTTPStepInvalidChecksum, errUtils.ErrChecksumInvalid}},
		{"unknown algorithm", schema.WorkflowStep{ResponseFile: "out", Checksum: "crc32:abcd"}, []error{errUtils.ErrHTTPStepInvalidChecksum, errUtils.ErrFileDigestAlgorithm}},
		{"expect.response with response_file", schema.WorkflowStep{ResponseFile: "out", Expect: &schema.Expect{Response: []string{"ok"}}}, []error{errUtils.ErrHTTPStepResponseFileExpect}},
		{"templated checksum is checked at run time", schema.WorkflowStep{ResponseFile: "out", Checksum: "{{ .vars.sum }}"}, nil},
		{"custom-delimiter checksum is checked at run time", schema.WorkflowStep{ResponseFile: "out", Checksum: "[[ .vars.sum ]]"}, nil},
		{"other custom delimiters are checked at run time", schema.WorkflowStep{ResponseFile: "out", Checksum: "<% .vars.sum %>"}, nil},
		{"template inside a literal prefix", schema.WorkflowStep{ResponseFile: "out", Checksum: "sha256:[[ .vars.sum ]]"}, nil},
		{"literal checksum with a bad digest", schema.WorkflowStep{ResponseFile: "out", Checksum: "sha256:abc"}, []error{errUtils.ErrHTTPStepInvalidChecksum}},
		{"expect.status with response_file", schema.WorkflowStep{ResponseFile: "out", Checksum: digest, Expect: &schema.Expect{Status: []int{200}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := tc.step
			step.Name, step.Type, step.URL = "download", "http", "https://example.com/file"
			err := mustGetHTTPHandler(t).Validate(&step)
			if len(tc.wantErr) == 0 {
				require.NoError(t, err)
				return
			}
			for _, want := range tc.wantErr {
				require.ErrorIs(t, err, want)
			}
		})
	}
}

func TestHTTPHandler_ResponseFileDestinationChecks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "link")
	symlinkErr := os.Symlink(target, link)

	cases := map[string]string{
		"directory":      dir,
		"missing parent": filepath.Join(dir, "missing", "out"),
	}
	if symlinkErr == nil {
		cases["symbolic link"] = link
	}
	for name, destination := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			server := payloadServer(t, http.StatusOK, []byte("body"), &calls)
			_, err := executeHTTP(t, &schema.WorkflowStep{URL: server.URL, ResponseFile: destination})
			require.ErrorIs(t, err, errUtils.ErrHTTPStepResponseFileInvalid)
			assert.Zero(t, calls.Load(), "the request must not be sent")
		})
	}
	kept, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(kept))
}

func TestHTTPHandler_TemplatedChecksumResolvedAtRunTime(t *testing.T) {
	t.Parallel()
	body := []byte("templated")
	vars := NewVariables()
	vars.Flags["sum"] = sha256Checksum(body)
	destination := filepath.Join(t.TempDir(), "out")
	step := &schema.WorkflowStep{Name: "t", Type: "http", URL: payloadServer(t, http.StatusOK, body, nil).URL, ResponseFile: destination, Checksum: "{{ .flags.sum }}"}
	_, err := mustGetHTTPHandler(t).Execute(context.Background(), step, vars)
	require.NoError(t, err)

	vars.Flags["sum"] = "bogus"
	_, err = mustGetHTTPHandler(t).Execute(context.Background(), step, vars)
	require.ErrorIs(t, err, errUtils.ErrHTTPStepInvalidChecksum)
}

func TestHTTPHandler_CustomDelimiterChecksumResolvedAtRunTime(t *testing.T) {
	t.Parallel()
	body := []byte("square")
	vars := NewVariables()
	vars.SetTemplateDelimiters(squareDelims)
	vars.Flags["sum"] = sha256Checksum(body)
	step := &schema.WorkflowStep{
		Name: "t", Type: "http", URL: payloadServer(t, http.StatusOK, body, nil).URL,
		ResponseFile: filepath.Join(t.TempDir(), "out"), Checksum: "[[ .flags.sum ]]",
	}
	require.NoError(t, mustGetHTTPHandler(t).Validate(step))
	_, err := mustGetHTTPHandler(t).Execute(context.Background(), step, vars)
	require.NoError(t, err)
}

func TestHTTPHandler_CheckFalseProbe(t *testing.T) {
	t.Parallel()
	unchecked := func() *bool { v := false; return &v }

	t.Run("unexpected status returns normally", func(t *testing.T) {
		t.Parallel()
		server := payloadServer(t, http.StatusUnauthorized, []byte(`{"error":"unauthorized"}`), nil)
		result, err := executeHTTP(t, &schema.WorkflowStep{URL: server.URL, Check: unchecked()})
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, result.Metadata[metaStatusCode])
		assert.Equal(t, `{"error":"unauthorized"}`, result.Value)
		assert.NotContains(t, result.Metadata, metaError)
		assert.Equal(t, 1, result.Metadata[metaAttempts])
	})

	t.Run("connection refused returns status 0 after retries", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.NotFoundHandler())
		url := server.URL
		server.Close()
		result, err := executeHTTP(t, &schema.WorkflowStep{URL: url, Check: unchecked(), Retry: fastRetry(t, 2)})
		require.NoError(t, err)
		assert.Equal(t, 0, result.Metadata[metaStatusCode])
		assert.Contains(t, result.Metadata[metaError], "http transport error")
		assert.Equal(t, 2, result.Metadata[metaAttempts])
		assert.Empty(t, result.Value)
	})

	t.Run("checksum mismatch and oversized body carry error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		server := payloadServer(t, http.StatusOK, []byte("tampered"), nil)
		result, err := executeHTTP(t, &schema.WorkflowStep{URL: server.URL, Check: unchecked(), ResponseFile: filepath.Join(dir, "out"), Checksum: sha256Checksum([]byte("original"))})
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, result.Metadata[metaStatusCode])
		assert.Contains(t, result.Metadata[metaError], "checksum mismatch")
		requireOnlyEntries(t, dir)

		large := payloadServer(t, http.StatusOK, bytes.Repeat([]byte("a"), int(httpMaxResponseBodyBytes)+1), nil)
		result, err = executeHTTP(t, &schema.WorkflowStep{URL: large.URL, Check: unchecked()})
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, result.Metadata[metaStatusCode])
		assert.Contains(t, result.Metadata[metaError], strconv.FormatInt(httpMaxResponseBodyBytes, 10))
	})

	t.Run("local file failures still fail", func(t *testing.T) {
		t.Parallel()
		server := payloadServer(t, http.StatusOK, []byte("body"), nil)
		_, err := executeHTTP(t, &schema.WorkflowStep{URL: server.URL, Check: unchecked(), ResponseFile: filepath.Join(t.TempDir(), "missing", "out")})
		require.ErrorIs(t, err, errUtils.ErrHTTPStepResponseFileInvalid)
	})

	t.Run("context cancellation still fails", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		}))
		t.Cleanup(server.Close)
		step := &schema.WorkflowStep{Name: "probe", Type: "http", URL: server.URL, Check: unchecked()}
		_, err := mustGetHTTPHandler(t).Execute(ctx, step, NewVariables())
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.Canceled), "cancellation must surface: %v", err)
	})
}
