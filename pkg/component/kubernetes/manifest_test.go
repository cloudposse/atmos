package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestManifestLoaderLoadsInlineAndPathManifests(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "service.yaml"), []byte(`
apiVersion: v1
kind: Service
metadata:
  name: app
spec:
  ports:
    - port: 80
`), 0o644))

	loader := manifestLoader{
		componentPath: dir,
		provider:      ProviderKubectl,
	}

	objects, err := loader.Load(map[string]any{
		"manifests": []any{map[string]any{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]any{
				"name": "settings",
			},
		}},
		"paths": []any{"service.yaml"},
	})

	require.NoError(t, err)
	require.Len(t, objects, 2)
	require.Equal(t, "ConfigMap", objects[0].GetKind())
	require.Equal(t, "settings", objects[0].GetName())
	require.Equal(t, "Service", objects[1].GetKind())
	require.Equal(t, "app", objects[1].GetName())
}

func TestManifestLoaderRendersKustomizeDirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(`
resources:
  - deployment.yaml
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "deployment.yaml"), []byte(`
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app
spec:
  selector:
    matchLabels:
      app: app
  template:
    metadata:
      labels:
        app: app
    spec:
      containers:
        - name: app
          image: nginx
`), 0o644))

	loader := manifestLoader{
		componentPath: dir,
		provider:      ProviderKustomize,
	}

	objects, err := loader.Load(map[string]any{
		"paths": []any{"."},
	})

	require.NoError(t, err)
	require.Len(t, objects, 1)
	require.Equal(t, "Deployment", objects[0].GetKind())
	require.Equal(t, "app", objects[0].GetName())
}

func TestManifestLoaderUsesComponentPathWhenNoInputsConfigured(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "namespace.yaml"), []byte(`
apiVersion: v1
kind: Namespace
metadata:
  name: demo
`), 0o644))

	objects, err := (manifestLoader{componentPath: dir, provider: ProviderKubectl}).Load(map[string]any{})

	require.NoError(t, err)
	require.Len(t, objects, 1)
	require.Equal(t, "Namespace", objects[0].GetKind())
}

func TestManifestFilesInDirFiltersAndSortsManifestFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "ignored.yaml"), []byte("ignored"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yml"), []byte("b"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("a"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "c.json"), []byte("{}"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("notes"), 0o644))

	files, err := manifestFilesInDir(dir)

	require.NoError(t, err)
	require.Equal(t, []string{
		filepath.Join(dir, "a.yaml"),
		filepath.Join(dir, "b.yml"),
		filepath.Join(dir, "c.json"),
	}, files)
}

func TestManifestLoaderErrors(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "missing-kind.yaml"), []byte(`
apiVersion: v1
metadata:
  name: broken
`), 0o644))

	_, err := (manifestLoader{componentPath: dir}).Load(map[string]any{"manifests": []any{42}})
	require.ErrorContains(t, err, "manifest entries must be YAML strings or maps")

	_, err = (manifestLoader{componentPath: dir}).Load(map[string]any{"paths": []any{"does-not-exist.yaml"}})
	require.ErrorContains(t, err, "failed to stat Kubernetes path")

	_, err = loadManifestFile(filepath.Join(dir, "missing-kind.yaml"))
	require.ErrorContains(t, err, "manifest is missing apiVersion or kind")

	_, err = decodeObjects([]byte("apiVersion: v1\nkind: ["))
	require.ErrorContains(t, err, "failed to decode Kubernetes manifest")
}

func TestLoadManifestValueDecodesMapAndString(t *testing.T) {
	loader := manifestLoader{}

	// Map input is marshalled to YAML and decoded into objects.
	objects, err := loader.loadManifestValue(map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": "settings"},
	})
	require.NoError(t, err)
	require.Len(t, objects, 1)
	require.Equal(t, "ConfigMap", objects[0].GetKind())
	require.Equal(t, "settings", objects[0].GetName())

	// String input is decoded directly.
	objects, err = loader.loadManifestValue("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n")
	require.NoError(t, err)
	require.Len(t, objects, 1)
	require.Equal(t, "Namespace", objects[0].GetKind())
}

func TestLoadManifestValueRejectsUnsupportedType(t *testing.T) {
	_, err := manifestLoader{}.loadManifestValue(42)
	require.ErrorIs(t, err, errUtils.ErrManifestEntryInvalidType)
}

func TestLoadManifestFileReturnsReadError(t *testing.T) {
	_, err := loadManifestFile(filepath.Join(t.TempDir(), "does-not-exist.yaml"))
	require.ErrorContains(t, err, "failed to read Kubernetes manifest")
}

func TestRenderKustomizeReturnsErrorForInvalidKustomization(t *testing.T) {
	dir := t.TempDir()
	// A kustomization referencing a missing resource fails the kustomize build.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(`
resources:
  - missing.yaml
`), 0o644))

	_, err := renderKustomize(dir)
	require.ErrorContains(t, err, "failed to render kustomize path")
}

func TestDecodeObjectsHandlesEmptyDocumentsAndLists(t *testing.T) {
	objects, err := decodeObjects([]byte(`
---
apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: ConfigMap
    metadata:
      name: settings
---
`))

	require.NoError(t, err)
	require.Len(t, objects, 1)
	require.Equal(t, "ConfigMap", objects[0].GetKind())
	require.Equal(t, "settings", objects[0].GetName())
}

func TestManifestPathHelpers(t *testing.T) {
	assert.True(t, isManifestFile("app.yaml"))
	assert.True(t, isManifestFile("app.yml"))
	assert.True(t, isManifestFile("app.json"))
	assert.False(t, isManifestFile("app.txt"))

	dir := t.TempDir()
	assert.False(t, hasKustomizationFile(dir))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Kustomization"), []byte("resources: []"), 0o644))
	assert.True(t, hasKustomizationFile(dir))

	relative, err := resolvePath(dir, "relative.yaml")
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(filepath.Join(dir, "relative.yaml")), relative)

	// Use a platform-native absolute path: "/tmp/..." is not absolute on Windows
	// (it lacks a drive letter), but t.TempDir() is absolute on every OS.
	absInput := filepath.Join(t.TempDir(), "absolute.yaml")
	absolute, err := resolvePath(dir, absInput)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(absInput), absolute)

	// Relative traversal that escapes the component directory is rejected.
	_, err = resolvePath(dir, filepath.Join("..", "..", "etc", "passwd"))
	require.ErrorIs(t, err, errUtils.ErrManifestPathTraversal)

	anySlice, err := asAnySlice([]string{"one", "two"})
	require.NoError(t, err)
	assert.Equal(t, []any{"one", "two"}, anySlice)

	single, err := asAnySlice("one")
	require.NoError(t, err)
	assert.Equal(t, []any{"one"}, single)

	// Unsupported types fail loudly instead of being silently dropped.
	_, err = asAnySlice(42)
	require.ErrorIs(t, err, errUtils.ErrManifestEntryInvalidType)

	strSlice, err := asStringSlice([]any{"one", "", 2})
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, strSlice)
}

func TestManifestRelativeWorkdir(t *testing.T) {
	t.Chdir(t.TempDir())
	root := filepath.Join(".workdir", "kubernetes", "dev-demo")
	for _, dir := range []string{filepath.Join(root, "files", "nested"), filepath.Join(root, root)} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	for path, name := range map[string]string{
		"files/demo.yaml": "selected", "files/nested/two.json": "nested", filepath.Join(root, "stale.yaml"): "stale",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"`+name+`"}}`), 0o600))
	}
	absolute, err := filepath.Abs(root)
	require.NoError(t, err)
	for _, dir := range []string{root, absolute} {
		objects, err := (manifestLoader{componentPath: dir}).Load(nil)
		require.NoError(t, err)
		require.Len(t, objects, 2)
		assert.Equal(t, "selected", objects[0].GetName())
		assert.Equal(t, "nested", objects[1].GetName())
	}
}

func TestManifestDiscoveryExcludesAtmosMetadata(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".atmos", "nested"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, "metadata.json"), []byte("{}"), 0o600))
	}
	files, err := manifestFilesInDir(root)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(root, "nested", "metadata.json")}, files)
}

// TestManifestLoaderWarnsAboutKustomizationFileWithKubectl verifies that a
// Kustomization file walked by the kubectl provider produces a warning that
// suggests provider kustomize, and that the kustomize provider does not warn.
func TestManifestLoaderWarnsAboutKustomizationFileWithKubectl(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "configmap.yaml"), []byte(`
apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(`
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - configmap.yaml
`), 0o644))

	var objects []*unstructured.Unstructured
	_, stderr := captureKubernetesOutput(t, func() {
		var err error
		objects, err = (manifestLoader{componentPath: dir, provider: ProviderKubectl}).Load(map[string]any{})
		require.NoError(t, err)
	})
	require.Len(t, objects, 2)
	assert.Equal(t, "ConfigMap", objects[0].GetKind())
	assert.Equal(t, "Kustomization", objects[1].GetKind())
	assert.Contains(t, stderr, "kustomization.yaml")
	assert.Contains(t, stderr, "provider: kustomize")

	_, stderr = captureKubernetesOutput(t, func() {
		objects, err := (manifestLoader{componentPath: dir, provider: ProviderKustomize}).Load(map[string]any{})
		require.NoError(t, err)
		require.Len(t, objects, 1)
		assert.Equal(t, "ConfigMap", objects[0].GetKind())
	})
	assert.NotContains(t, stderr, "provider: kustomize")
}

// TestWarnKustomizationFiles verifies which walked files trigger the warning: only
// Kustomize root file names, and never with the kustomize provider.
func TestWarnKustomizationFiles(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name     string
		files    []string
		provider string
		wantWarn bool
	}{
		{name: "kustomization.yaml with kubectl", files: []string{filepath.Join(dir, "kustomization.yaml")}, provider: ProviderKubectl, wantWarn: true},
		{name: "kustomization.yml with kubectl", files: []string{filepath.Join(dir, "kustomization.yml")}, provider: ProviderKubectl, wantWarn: true},
		{name: "Kustomization with kubectl", files: []string{filepath.Join(dir, "Kustomization")}, provider: ProviderKubectl, wantWarn: true},
		{name: "plain manifest with kubectl", files: []string{filepath.Join(dir, "deployment.yaml")}, provider: ProviderKubectl},
		{name: "kustomization with kustomize provider", files: []string{filepath.Join(dir, "kustomization.yaml")}, provider: ProviderKustomize},
		{name: "no files", provider: ProviderKubectl},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, stderr := captureKubernetesOutput(t, func() { warnKustomizationFiles(tt.files, tt.provider) })
			if tt.wantWarn {
				assert.Contains(t, stderr, filepath.Base(tt.files[0]))
				assert.Contains(t, stderr, "provider: kustomize")
				return
			}
			assert.NotContains(t, stderr, "provider: kustomize")
		})
	}
}
