package manifest

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

const listYAML = `apiVersion: v1
kind: List
items:
- apiVersion: v1
  kind: ConfigMap
  metadata:
    name: a
    namespace: demo
- apiVersion: v1
  kind: Secret
  metadata:
    name: b
    namespace: demo
`

func TestDecodeObjects_ExpandsList(t *testing.T) {
	objects, err := DecodeObjects([]byte(listYAML))
	require.NoError(t, err)
	require.Len(t, objects, 2)
	assert.Equal(t, "ConfigMap", objects[0].GetKind())
	assert.Equal(t, "a", objects[0].GetName())
	assert.Equal(t, "Secret", objects[1].GetKind())
	assert.Equal(t, "b", objects[1].GetName())
}

func TestDecodeObjects_DecodeError(t *testing.T) {
	// Unterminated YAML flow sequence is a hard decode error (not EOF).
	_, err := DecodeObjects([]byte("apiVersion: v1\nkind: [unterminated\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to decode Kubernetes manifest")
}

func TestWriteObjects_OutputDirSingleManifest(t *testing.T) {
	objects, err := DecodeObjects([]byte(twoDocYAML))
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, WriteObjects(objects, RenderOptions{OutputDir: dir, Noun: "Helm"}))

	// The non-split OutputDir mode writes a single manifest.yaml.
	data, err := os.ReadFile(filepath.Join(dir, "manifest.yaml"))
	require.NoError(t, err)
	decoded, err := DecodeObjects(data)
	require.NoError(t, err)
	require.Len(t, decoded, 2)
}

func TestWriteObjects_DefaultStdout(t *testing.T) {
	objects, err := DecodeObjects([]byte(twoDocYAML))
	require.NoError(t, err)

	// With no Output/OutputDir, the multi-document YAML goes to stdout.
	require.NoError(t, WriteObjects(objects, RenderOptions{Noun: "Helm"}))
}

func TestWriteObjects_HighlightsStdoutWhenColorForced(t *testing.T) {
	objects, err := DecodeObjects([]byte(twoDocYAML))
	require.NoError(t, err)

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Settings.Terminal.ForceColor = true
	atmosConfig.Settings.Terminal.SyntaxHighlighting.Enabled = true

	output := captureManifestStdout(t, func() {
		require.NoError(t, WriteObjects(objects, RenderOptions{Noun: "Helm", AtmosConfig: atmosConfig}))
	})

	require.Contains(t, output, "\x1b[")
	require.Contains(t, output, "Service")
}

func captureManifestStdout(t *testing.T, fn func()) string {
	t.Helper()

	originalStdout := os.Stdout
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = writer
	t.Cleanup(func() {
		os.Stdout = originalStdout
		_ = reader.Close()
	})

	fn()

	require.NoError(t, writer.Close())
	output, err := io.ReadAll(reader)
	require.NoError(t, err)
	return string(output)
}

// TestWriteObjects_StdoutStreamsConcatenateAsMultiDocumentYAML verifies that
// consecutive stdout writes (one per component in a bulk render) stay a valid
// multi-document YAML stream.
func TestWriteObjects_StdoutStreamsConcatenateAsMultiDocumentYAML(t *testing.T) {
	objects, err := DecodeObjects([]byte(twoDocYAML))
	require.NoError(t, err)

	output := captureManifestStdout(t, func() {
		require.NoError(t, WriteObjects(objects, RenderOptions{Noun: "Helm"}))
		require.NoError(t, WriteObjects(objects, RenderOptions{Noun: "Helm"}))
	})

	require.True(t, strings.HasPrefix(output, "---\n"), "stdout stream must open with a document marker: %q", output)
	require.Equal(t, 4, strings.Count(output, "---\n"), "every object must be separated by a document marker: %q", output)

	decoded, err := DecodeObjects([]byte(output))
	require.NoError(t, err)
	require.Len(t, decoded, 4)
	assert.Equal(t, objects[0].GetName(), decoded[0].GetName())
	assert.Equal(t, objects[1].GetName(), decoded[3].GetName())

	empty := captureManifestStdout(t, func() {
		require.NoError(t, writeManifestStdout(nil, nil))
	})
	assert.Empty(t, empty)
}
