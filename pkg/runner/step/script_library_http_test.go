package step

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestScriptLibraryHTTPResponseFile(t *testing.T) {
	body := []byte("k3s binary")
	server := payloadServer(t, http.StatusOK, body, nil)
	_, _, err := runLibrarySource(t, fmt.Sprintf(`steps.http(url = %q, response_file = "bin/k3s")`, server.URL))
	// The parent directory must exist; the first call proves it is not created implicitly.
	require.ErrorIs(t, err, errUtils.ErrHTTPStepResponseFileInvalid)

	result, _, err := runLibrarySource(t, fmt.Sprintf(`r = steps.http(url = %q, response_file = "k3s", checksum = %q)
output = [r.value, r.metadata["status_code"], r.metadata["bytes"], r.metadata["response_file"]]`, server.URL, sha256Checksum(body)))
	require.NoError(t, err)
	var fields []any
	require.NoError(t, json.Unmarshal([]byte(result.Value), &fields))
	require.Len(t, fields, 4)
	assert.Equal(t, "", fields[0])
	assert.EqualValues(t, http.StatusOK, fields[1])
	assert.EqualValues(t, len(body), fields[2])
	path, ok := fields[3].(string)
	require.True(t, ok)
	assert.True(t, filepath.IsAbs(path))
	assert.Equal(t, "k3s", filepath.Base(path))
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, body, written)
}

func TestScriptLibraryHTTPChecksumMismatchRaises(t *testing.T) {
	server := payloadServer(t, http.StatusOK, []byte("tampered"), nil)
	_, _, err := runLibrarySource(t, fmt.Sprintf(`steps.http(url = %q, response_file = "out", checksum = %q)`, server.URL, sha256Checksum([]byte("original"))))
	require.ErrorIs(t, err, errUtils.ErrHTTPStepChecksumMismatch)
}

func TestScriptLibraryHTTPCheckFalse(t *testing.T) {
	unauthorized := payloadServer(t, http.StatusUnauthorized, []byte(`{"error":"unauthorized"}`), nil)
	pending := payloadServer(t, http.StatusOK, []byte(`{"state":"pending"}`), nil)
	closed := httptest.NewServer(http.NotFoundHandler())
	refused := closed.URL
	closed.Close()

	result, _, err := runLibrarySource(t, fmt.Sprintf(`def probe(url):
    r = steps.http(url = url, check = False)
    if r.metadata["status_code"] == 0:
        return ["down", r.metadata["error"] != ""]
    if r.metadata["status_code"] == 401:
        return ["unauthorized", json.decode(r.value)["error"]]
    return [r.data["state"], "error" in r.metadata]
output = [probe(%q), probe(%q), probe(%q)]`, refused, unauthorized.URL, pending.URL))
	require.NoError(t, err)
	assert.JSONEq(t, `[["down",true],["unauthorized","unauthorized"],["pending",false]]`, result.Value)

	_, _, err = runLibrarySource(t, fmt.Sprintf(`steps.http(url = %q)`, unauthorized.URL))
	require.ErrorIs(t, err, errUtils.ErrHTTPStepUnexpectedStatus)
}
