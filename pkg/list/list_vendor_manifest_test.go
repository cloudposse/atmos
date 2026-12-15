package list

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/list/extract"
	"github.com/cloudposse/atmos/pkg/schema"
)

const listRootManifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: root
spec:
  imports:
    - vendor/networking
  sources:
    - component: weather
      source: github.com/cloudposse/atmos//examples/demo-library/weather?ref={{.Version}}
      version: 1.2.3
      tags: [demo]
      targets:
        - components/terraform/{{ .Component | upper }}/{{ .Version | replace "." "-" }}
`

const listImportedManifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: networking
spec:
  sources:
    - component: vpc
      source: github.com/cloudposse/terraform-aws-vpc?ref={{.Version}}
      version: 2.0.0
      tags: [networking]
      targets:
        - components/terraform/vpc/{{ .Version }}
        - path: components/terraform/vpc-next
          version: 3.0.0
`

// writeListVendorProject writes a project whose root vendor.yaml imports vendor/networking.yaml
// (without the extension) and chdirs into it. Returns the project root.
func writeListVendorProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "vendor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "vendor.yaml"), []byte(listRootManifest), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "vendor", "networking.yaml"), []byte(listImportedManifest), 0o644))
	return root
}

func findVendorInfo(t *testing.T, infos []extract.VendorInfo, component, folder string) extract.VendorInfo {
	t.Helper()
	for _, info := range infos {
		if info.Component == component && info.Folder == folder {
			return info
		}
	}
	require.Failf(t, "row not found", "component %q with folder %q not in %+v", component, folder, infos)
	return extract.VendorInfo{}
}

// TestGetVendorInfos_DefaultManifestWithoutVendorBasePath proves `list vendor` finds vendor.yaml
// the same way `vendor pull` does when vendor.base_path is not set.
func TestGetVendorInfos_DefaultManifestWithoutVendorBasePath(t *testing.T) {
	root := writeListVendorProject(t)
	atmosConfig := &schema.AtmosConfiguration{BasePath: root}

	infos, err := GetVendorInfos(atmosConfig)
	require.NoError(t, err)

	// Folder is rendered from the manifest target template, so it keeps forward slashes on every OS.
	weather := findVendorInfo(t, infos, "weather", "components/terraform/WEATHER/1-2-3")
	assert.Equal(t, extract.VendorTypeVendor, weather.Type)
	assert.Equal(t, "vendor.yaml", weather.Manifest)
	assert.Equal(t, []string{"demo"}, weather.Tags)
}

// TestGetVendorInfos_FollowsManifestImports proves sources declared only in an imported manifest
// are listed, with the imported manifest as their Manifest and per-target versions honored.
func TestGetVendorInfos_FollowsManifestImports(t *testing.T) {
	root := writeListVendorProject(t)
	atmosConfig := &schema.AtmosConfiguration{BasePath: root}

	infos, err := GetVendorInfos(atmosConfig)
	require.NoError(t, err)
	require.Len(t, infos, 3)

	vpc := findVendorInfo(t, infos, "vpc", "components/terraform/vpc/2.0.0")
	assert.Equal(t, filepath.Join("vendor", "networking.yaml"), vpc.Manifest)
	assert.Equal(t, []string{"networking"}, vpc.Tags)
	findVendorInfo(t, infos, "vpc", "components/terraform/vpc-next")

	// Rows are sorted by component name.
	assert.Equal(t, "vpc", infos[0].Component)
	assert.Equal(t, "weather", infos[len(infos)-1].Component)
}

// TestGetVendorInfos_VendorBasePathDirectory proves a vendor.base_path directory of manifests is
// read like `vendor pull` reads it.
func TestGetVendorInfos_VendorBasePathDirectory(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	manifests := filepath.Join(root, "vendor.d")
	require.NoError(t, os.MkdirAll(manifests, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(manifests, "networking.yaml"), []byte(listImportedManifest), 0o644))
	atmosConfig := &schema.AtmosConfiguration{BasePath: root, Vendor: schema.Vendor{BasePath: "vendor.d"}}

	infos, err := GetVendorInfos(atmosConfig)
	require.NoError(t, err)
	require.Len(t, infos, 2)
	vpc := findVendorInfo(t, infos, "vpc", "components/terraform/vpc/2.0.0")
	assert.Equal(t, filepath.Join("vendor.d", "networking.yaml"), vpc.Manifest)
}

// TestGetVendorInfos_ErrorsAndEmptyProjects covers the negative paths: an import cycle is reported
// like `vendor pull` reports it, a missing vendor.base_path lists nothing, and a project with no
// manifest at all returns ErrNoVendorConfigsFound.
func TestGetVendorInfos_ErrorsAndEmptyProjects(t *testing.T) {
	t.Run("self import", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)
		require.NoError(t, os.WriteFile(filepath.Join(root, "vendor.yaml"), []byte(`apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  imports:
    - vendor.yaml
`), 0o644))

		_, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root})
		require.Error(t, err)
	})

	t.Run("malformed manifest", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)
		require.NoError(t, os.WriteFile(filepath.Join(root, "vendor.yaml"), []byte("spec: ["), 0o644))

		_, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root})
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrNoVendorConfigsFound)
	})

	t.Run("missing vendor base path", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)

		_, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root, Vendor: schema.Vendor{BasePath: "does-not-exist"}})
		require.ErrorIs(t, err, ErrNoVendorConfigsFound)
	})

	t.Run("no manifest", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)

		_, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root})
		require.ErrorIs(t, err, ErrNoVendorConfigsFound)
	})
}

func TestRenderVendorTarget(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	tests := []struct {
		name      string
		target    string
		component string
		version   string
		expected  string
	}{
		{name: "plain path", target: "components/terraform/vpc", component: "vpc", version: "1.0.0", expected: "components/terraform/vpc"},
		{name: "component and version", target: "path/{{ .Component }}/{{ .Version }}", component: "vpc", version: "1.0.0", expected: "path/vpc/1.0.0"},
		{name: "spaceless placeholders", target: "path/{{.Component}}/{{.Version}}", component: "vpc", version: "1.0.0", expected: "path/vpc/1.0.0"},
		{name: "sprig functions", target: `path/{{ .Component | upper }}/{{ .Version | replace "." "-" }}`, component: "vpc", version: "1.0.0", expected: "path/VPC/1-0-0"},
		{name: "empty version renders empty", target: "path/{{ .Component }}/{{ .Version }}", component: "vpc", version: "", expected: "path/vpc/"},
		{name: "malformed template is listed as written", target: "path/{{ .Component", component: "vpc", version: "1.0.0", expected: "path/{{ .Component"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, renderVendorTarget(atmosConfig, "target", tt.target, tt.component, tt.version))
		})
	}
}

func TestVendorManifestDisplayPath(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "vendor", "networking.yaml")
	outside := filepath.Join(t.TempDir(), "vendor.yaml")

	assert.Equal(t, filepath.Join("vendor", "networking.yaml"), vendorManifestDisplayPath(&schema.AtmosConfiguration{BasePath: root}, inside))
	assert.Equal(t, filepath.Join("vendor", "networking.yaml"), vendorManifestDisplayPath(&schema.AtmosConfiguration{BasePathAbsolute: root, BasePath: "."}, inside))
	assert.Equal(t, outside, vendorManifestDisplayPath(&schema.AtmosConfiguration{BasePath: root}, outside))
}

// TestSourceVendorInfos_FallsBackToRootManifest proves a source without a recorded manifest file is
// attributed to the root manifest.
func TestSourceVendorInfos_FallsBackToRootManifest(t *testing.T) {
	root := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: root}
	source := &schema.AtmosVendorSource{
		Component: "vpc",
		Version:   "1.0.0",
		Targets:   schema.AtmosVendorTargets{{Path: "components/terraform/vpc"}},
	}

	infos := sourceVendorInfos(atmosConfig, 0, source, filepath.Join(root, "vendor.yaml"))

	require.Len(t, infos, 1)
	assert.Equal(t, "vendor.yaml", infos[0].Manifest)
	assert.Equal(t, "components/terraform/vpc", infos[0].Folder)
}
