package list

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

const listBasePathRootManifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: root
spec:
  settings:
    base_path: components/terraform
  imports:
    - vendor/helmfile
  sources:
    - component: vpc
      source: github.com/cloudposse/terraform-aws-vpc?ref={{.Version}}
      version: 2.0.0
      targets:
        - "{{ .Component }}/{{ .Version }}"
`

const listBasePathImportedManifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: helmfile
spec:
  settings:
    base_path: components/helmfile
  sources:
    - component: app
      source: github.com/cloudposse/helmfiles//app?ref={{.Version}}
      version: 1.0.0
      targets:
        - app
`

// TestGetVendorInfos_ManifestTargetBasePath proves `list vendor` shows the folder `vendor pull`
// writes to: each manifest's spec.settings.base_path applies to its own sources, and earlier
// editions ignore it.
func TestGetVendorInfos_ManifestTargetBasePath(t *testing.T) {
	tests := []struct {
		name       string
		edition    string
		wantVPC    string
		wantApp    string
		wantRowLen int
	}{
		{name: "unpinned project", wantVPC: "components/terraform/vpc/2.0.0", wantApp: "components/helmfile/app", wantRowLen: 2},
		{name: "earlier edition", edition: "2026-12-01", wantVPC: "vpc/2.0.0", wantApp: "app", wantRowLen: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			require.NoError(t, os.MkdirAll(filepath.Join(root, "vendor"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "vendor.yaml"), []byte(listBasePathRootManifest), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "vendor", "helmfile.yaml"), []byte(listBasePathImportedManifest), 0o644))

			infos, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root, Edition: tt.edition})
			require.NoError(t, err)
			require.Len(t, infos, tt.wantRowLen)
			findVendorInfo(t, infos, "vpc", tt.wantVPC)
			app := findVendorInfo(t, infos, "app", tt.wantApp)
			assert.Equal(t, filepath.Join("vendor", "helmfile.yaml"), app.Manifest)
		})
	}
}

func TestGetVendorInfos_MalformedEditionWithTargetBasePath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "vendor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "vendor.yaml"), []byte(listBasePathRootManifest), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "vendor", "helmfile.yaml"), []byte(listBasePathImportedManifest), 0o644))

	_, err := GetVendorInfos(&schema.AtmosConfiguration{BasePath: root, Edition: "not-a-date"})
	require.Error(t, err)
}
