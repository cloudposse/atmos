package vendoring

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

const targetBasePathManifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: example
spec:
  settings:
    base_path: components/terraform
  sources:
    - component: vpc
      source: github.com/cloudposse/terraform-aws-vpc?ref={{.Version}}
      version: 2.0.0
      targets:
        - vpc
`

func TestReadVendorSources_RecordsTargetBasePath(t *testing.T) {
	tests := []struct {
		name         string
		manifest     string
		wantBasePath string
		wantManifest bool
	}{
		{name: "setting present", manifest: targetBasePathManifest, wantBasePath: "components/terraform", wantManifest: true},
		{name: "setting absent", manifest: importedManifest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := writeFile(t, t.TempDir(), "vendor.yaml", tt.manifest)
			sources, err := readVendorSources(file)
			require.NoError(t, err)
			require.Len(t, sources, 1)
			assert.Equal(t, tt.wantBasePath, sources[0].TargetBasePath)
			if tt.wantManifest {
				assert.Equal(t, file, sources[0].TargetBasePathManifest)
			} else {
				assert.Empty(t, sources[0].TargetBasePathManifest)
			}
		})
	}
}

func TestSourceTargetsType_TargetBasePath(t *testing.T) {
	withBase := &schema.AtmosVendorSource{
		TargetBasePath: "components/terraform",
		Targets:        schema.AtmosVendorTargets{{Path: "vpc"}},
	}
	absolute := &schema.AtmosVendorSource{
		TargetBasePath: "components/terraform",
		Targets:        schema.AtmosVendorTargets{{Path: filepath.Join(t.TempDir(), "vpc")}},
	}
	fullTarget := &schema.AtmosVendorSource{
		Targets: schema.AtmosVendorTargets{{Path: "components/helmfile/app"}},
	}
	tests := []struct {
		name          string
		src           *schema.AtmosVendorSource
		componentType string
		ignore        bool
		want          bool
	}{
		{name: "relative target under base path", src: withBase, componentType: "terraform", want: true},
		{name: "other type does not match", src: withBase, componentType: "helmfile", want: false},
		{name: "earlier edition ignores base path", src: withBase, componentType: "terraform", ignore: true, want: false},
		{name: "absolute target ignores base path", src: absolute, componentType: "terraform", want: false},
		{name: "full target without base path", src: fullTarget, componentType: "helmfile", want: true},
		{name: "full target unaffected by edition", src: fullTarget, componentType: "helmfile", ignore: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sourceTargetsType(tt.src, tt.componentType, tt.ignore))
		})
	}
}

func TestApplyTargetBasePathEditionOnUpdateParams(t *testing.T) {
	tests := []struct {
		name       string
		config     *schema.AtmosConfiguration
		wantIgnore bool
		wantErr    bool
	}{
		{name: "nil config uses the new behavior", config: nil},
		{name: "unpinned project uses the new behavior", config: &schema.AtmosConfiguration{}},
		{name: "earlier edition ignores the setting", config: &schema.AtmosConfiguration{Edition: "2026-12-01"}, wantIgnore: true},
		{name: "malformed edition is an error", config: &schema.AtmosConfiguration{Edition: "not-a-date"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := &UpdateParams{}
			err := params.applyTargetBasePathEdition(tt.config)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantIgnore, params.ignoreTargetBasePath)
			// The filter honors the flag.
			src := &schema.AtmosVendorSource{
				TargetBasePath: "components/terraform",
				Targets:        schema.AtmosVendorTargets{{Path: "vpc"}},
			}
			params.Type = "terraform"
			assert.Equal(t, !tt.wantIgnore, sourceMatchesFilter(src, params))
		})
	}
}
