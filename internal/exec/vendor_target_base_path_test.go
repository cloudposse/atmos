package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel for the user-facing setting these tests exercise.
var _ = schema.AtmosVendorSettings{BasePath: ""}

// targetBasePathProject is a temporary project with local component sources and vendor manifests:
// a root manifest that sets spec.settings.base_path, an imported manifest with a different
// base_path, and an imported manifest without one.
type targetBasePathProject struct {
	root         string
	rootManifest string
	absTarget    string
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func newTargetBasePathProject(t *testing.T) *targetBasePathProject {
	t.Helper()
	root := t.TempDir()
	sources := t.TempDir()
	for _, name := range []string{"vpc", "rds", "app", "misc", "abs"} {
		writeTestFile(t, filepath.Join(sources, name, "main.tf"), "# "+name+"\n")
	}
	absTarget := filepath.Join(root, "absolute", "abs")

	helmfileManifest := filepath.Join(root, "vendor", "helmfile.yaml")
	plainManifest := filepath.Join(root, "vendor", "plain.yaml")
	writeTestFile(t, helmfileManifest, `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: helmfile
spec:
  settings:
    base_path: components/helmfile
  sources:
    - component: app
      source: `+filepath.ToSlash(filepath.Join(sources, "app"))+`
      targets: ["app"]
`)
	writeTestFile(t, plainManifest, `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: plain
spec:
  sources:
    - component: misc
      source: `+filepath.ToSlash(filepath.Join(sources, "misc"))+`
      targets: ["misc"]
`)
	rootManifest := filepath.Join(root, "vendor.yaml")
	writeTestFile(t, rootManifest, `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: root
spec:
  settings:
    base_path: components/terraform
  imports:
    - `+filepath.ToSlash(helmfileManifest)+`
    - `+filepath.ToSlash(plainManifest)+`
  sources:
    - component: vpc
      source: `+filepath.ToSlash(filepath.Join(sources, "vpc"))+`
      targets: ["vpc"]
    - component: rds
      source: `+filepath.ToSlash(filepath.Join(sources, "rds"))+`
      version: "1.2.0"
      targets: ["{{ .Component }}/{{ .Version }}"]
    - component: abs
      source: `+filepath.ToSlash(filepath.Join(sources, "abs"))+`
      targets: [`+`"`+filepath.ToSlash(absTarget)+`"`+`]
`)
	return &targetBasePathProject{root: root, rootManifest: rootManifest, absTarget: absTarget}
}

func (p *targetBasePathProject) pull(t *testing.T, editionPin string) {
	t.Helper()
	manifest, err := mergeVendorConfigFiles([]string{p.rootManifest})
	require.NoError(t, err)
	require.NoError(t, ExecuteAtmosVendorInternal(&executeVendorOptions{
		vendorConfigFileName: p.rootManifest,
		atmosConfig:          &schema.AtmosConfiguration{BasePath: p.root, Edition: editionPin},
		atmosVendorSpec:      manifest.Spec,
	}))
}

func TestMergeVendorConfigFilesRecordsTargetBasePath(t *testing.T) {
	p := newTargetBasePathProject(t)
	manifest, err := mergeVendorConfigFiles([]string{p.rootManifest})
	require.NoError(t, err)
	require.Len(t, manifest.Spec.Sources, 3)
	for _, source := range manifest.Spec.Sources {
		assert.Equal(t, "components/terraform", source.TargetBasePath, source.Component)
		assert.Equal(t, p.rootManifest, source.TargetBasePathManifest, source.Component)
	}
}

func TestVendorPullPlacesTargetsUnderManifestBasePath(t *testing.T) {
	p := newTargetBasePathProject(t)
	p.pull(t, "")

	// The root manifest's base_path applies to its own sources, including templated targets.
	assert.FileExists(t, filepath.Join(p.root, "components", "terraform", "vpc", "main.tf"))
	assert.FileExists(t, filepath.Join(p.root, "components", "terraform", "rds", "1.2.0", "main.tf"))
	// An imported manifest uses its own base_path, not the root manifest's.
	assert.FileExists(t, filepath.Join(p.root, "components", "helmfile", "app", "main.tf"))
	// An imported manifest without the setting keeps today's placement.
	assert.FileExists(t, filepath.Join(p.root, "misc", "main.tf"))
	assert.NoDirExists(t, filepath.Join(p.root, "components", "terraform", "misc"))
	// Absolute targets are not moved.
	assert.FileExists(t, filepath.Join(p.absTarget, "main.tf"))

	// The lock receipt records where the files were placed.
	lock, err := os.ReadFile(filepath.Join(p.root, "vendor.lock.yaml"))
	require.NoError(t, err)
	assert.Contains(t, filepath.ToSlash(string(lock)), "components/terraform/vpc")
	assert.Contains(t, filepath.ToSlash(string(lock)), "components/helmfile/app")
}

func TestVendorPullIgnoresManifestBasePathInEarlierEditions(t *testing.T) {
	p := newTargetBasePathProject(t)
	p.pull(t, "2026-12-01")

	assert.FileExists(t, filepath.Join(p.root, "vpc", "main.tf"))
	assert.FileExists(t, filepath.Join(p.root, "rds", "1.2.0", "main.tf"))
	assert.FileExists(t, filepath.Join(p.root, "app", "main.tf"))
	assert.FileExists(t, filepath.Join(p.root, "misc", "main.tf"))
	assert.NoDirExists(t, filepath.Join(p.root, "components"))
}

func TestVendorPullRejectsMalformedEditionWithBasePath(t *testing.T) {
	p := newTargetBasePathProject(t)
	manifest, err := mergeVendorConfigFiles([]string{p.rootManifest})
	require.NoError(t, err)
	err = ExecuteAtmosVendorInternal(&executeVendorOptions{
		vendorConfigFileName: p.rootManifest,
		atmosConfig:          &schema.AtmosConfiguration{BasePath: p.root, Edition: "not-a-date"},
		atmosVendorSpec:      manifest.Spec,
	})
	require.Error(t, err)
	// A malformed pin fails before anything is pulled.
	assert.NoDirExists(t, filepath.Join(p.root, "vpc"))
	assert.NoDirExists(t, filepath.Join(p.root, "components"))
	assert.NoFileExists(t, filepath.Join(p.root, "vendor.lock.yaml"))
}
