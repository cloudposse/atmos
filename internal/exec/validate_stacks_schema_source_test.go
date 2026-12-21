package exec

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func schemaConfigWithManifest(manifest string) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{
		Schemas: map[string]any{"atmos": schema.SchemaRegistry{Manifest: manifest}},
	}
}

// setTempDir redirects os.TempDir() to a per-test directory on every platform.
func setTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	return dir
}

func TestDownloadSchemaFromURL_Errors(t *testing.T) {
	setTempDir(t)

	tests := []struct {
		name     string
		manifest string
		wantIs   error
		wantText string
	}{
		{name: "unparsable URL", manifest: "http://[::1", wantText: "invalid URL"},
		{name: "unsupported scheme", manifest: "ftp://example.com/schema.json", wantIs: errUtils.ErrUnsupportedURLScheme},
		{name: "no file name", manifest: "https://example.com/", wantText: "failed to get the file name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := downloadSchemaFromURL(schemaConfigWithManifest(tt.manifest))
			require.Error(t, err)
			assert.Empty(t, path)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
			if tt.wantText != "" {
				assert.Contains(t, err.Error(), tt.wantText)
			}
		})
	}
}

func TestDownloadSchemaFromURL_DownloadFailure(t *testing.T) {
	setTempDir(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	path, err := downloadSchemaFromURL(schemaConfigWithManifest(server.URL + "/missing-schema.json"))
	require.Error(t, err)
	assert.Empty(t, path)
	assert.Contains(t, err.Error(), "failed to download the Atmos JSON Schema file 'missing-schema.json'")
}

func TestDownloadSchemaFromURL_Success(t *testing.T) {
	tmp := setTempDir(t)
	const body = `{"type":"object"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	path, err := downloadSchemaFromURL(schemaConfigWithManifest(server.URL + "/my-schema.json"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(tmp, "my-schema.json"), path)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, body, string(got))
}

func TestGetEmbeddedSchemaPath(t *testing.T) {
	tmp := setTempDir(t)

	path, err := getEmbeddedSchemaPath(&schema.AtmosConfiguration{})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(tmp, filepath.FromSlash(atmosManifestDefaultFileName)), path)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(got), "\"$schema\"", "the embedded manifest schema is written to the temp file")
}

func TestGetEmbeddedSchemaPath_WriteFailure(t *testing.T) {
	tmp := setTempDir(t)
	// A regular file where the "schemas" directory must be makes the directory creation fail.
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "schemas"), []byte("x"), 0o600))

	path, err := getEmbeddedSchemaPath(&schema.AtmosConfiguration{})
	require.Error(t, err)
	assert.Empty(t, path)
}
