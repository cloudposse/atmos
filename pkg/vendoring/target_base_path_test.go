package vendoring

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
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
			assert.Equal(t, tt.want, sourceTargetsType(tt.src, tt.componentType, tt.ignore, nil))
		})
	}
}

// TestSourceTargetsType_RendersTargets matches the rendered target, as pull places it: a template
// that renders to an absolute path ignores the base path.
func TestSourceTargetsType_RendersTargets(t *testing.T) {
	absolute := filepath.Join(t.TempDir(), "generated", "vpc")
	render := func(src *schema.AtmosVendorSource, index int) (string, error) {
		switch src.Targets[index].Path {
		case "{{ .Absolute }}":
			return absolute, nil
		case "{{ .Component }}":
			return "vpc", nil
		default:
			return "", errUtils.ErrInvalidTemplateFunc
		}
	}
	tests := []struct {
		name   string
		target string
		render TargetRenderer
		want   bool
	}{
		{name: "template rendering to an absolute path", target: "{{ .Absolute }}", render: render, want: false},
		{name: "template rendering to a relative path", target: "{{ .Component }}", render: render, want: true},
		{name: "template that fails to render is matched as written", target: "{{ .Broken }}", render: render, want: true},
		{name: "no renderer matches the target as written", target: "{{ .Absolute }}", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &schema.AtmosVendorSource{
				Component:      "vpc",
				TargetBasePath: "components/terraform",
				Targets:        schema.AtmosVendorTargets{{Path: tt.target}},
			}
			assert.Equal(t, tt.want, sourceTargetsType(src, "terraform", false, tt.render))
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

// TestUpdateWarnsOnceWhenEditionIgnoresBasePath covers both update entry points: a pinned earlier
// edition warns once, naming the declaring manifest, while the current edition stays silent.
func TestUpdateWarnsOnceWhenEditionIgnoresBasePath(t *testing.T) {
	ioCtx, err := iolib.NewContext()
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(ui.Reset)

	tests := []struct {
		name     string
		edition  string
		wantWarn bool
	}{
		{name: "earlier edition warns", edition: "2026-12-01", wantWarn: true},
		{name: "current edition is silent", edition: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "vendor.yaml")
			require.NoError(t, os.WriteFile(file, []byte(targetBasePathManifest), 0o644))
			var out bytes.Buffer
			t.Cleanup(iolib.PushUIWriter(&out))

			config := &schema.AtmosConfiguration{Edition: tt.edition}
			// Two passes, as `vendor update --pull-request` and `--group` run a discovery pass first.
			for range 2 {
				_, err := Update(config, &UpdateParams{VendorFiles: []string{file}, DryRun: true, Lister: newFakeLister()})
				require.NoError(t, err)
			}

			if !tt.wantWarn {
				assert.NotContains(t, out.String(), "is ignored")
				return
			}
			assert.Equal(t, 1, strings.Count(out.String(), "is ignored"), out.String())
			assert.Contains(t, out.String(), file)
		})
	}
}

// TestMemoizeTargetRenderer keeps the first result for each target, so a lock file written by
// another process during an update cannot change a filter decision already made.
func TestMemoizeTargetRenderer(t *testing.T) {
	assert.Nil(t, memoizeTargetRenderer(nil))

	calls := 0
	locked := false
	render := memoizeTargetRenderer(func(src *schema.AtmosVendorSource, index int) (string, error) {
		calls++
		if locked {
			return "/outside/vpc", nil
		}
		return src.Targets[index].Path, nil
	})
	src := &schema.AtmosVendorSource{Component: "vpc", Targets: schema.AtmosVendorTargets{{Path: "vpc"}, {Path: "other"}}}

	first, err := render(src, 0)
	require.NoError(t, err)
	locked = true
	again, err := render(src, 0)
	require.NoError(t, err)
	assert.Equal(t, "vpc", first)
	assert.Equal(t, first, again, "a later render must not change the decision")

	other, err := render(src, 1)
	require.NoError(t, err)
	assert.Equal(t, "/outside/vpc", other, "each target is rendered on its own")
	assert.Equal(t, 2, calls)
}
