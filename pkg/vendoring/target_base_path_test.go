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
			got, err := sourceTargetsType(tt.src, &typeFilter{componentType: tt.componentType, ignoreTargetBasePath: tt.ignore})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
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
			got, err := sourceTargetsType(src, &typeFilter{componentType: "terraform", render: tt.render})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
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
			params, err := (&UpdateParams{}).forInvocation(tt.config)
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
			got, err := sourceMatchesFilter("", src, params)
			require.NoError(t, err)
			assert.Equal(t, !tt.wantIgnore, got)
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

// TestMemoizeTargetRenderer keeps the first result for each target, so a tag pushed during an
// update cannot change a filter decision already made.
func TestMemoizeTargetRenderer(t *testing.T) {
	assert.Nil(t, memoizeTargetRenderer(nil))

	calls := 0
	pushed := false
	render := memoizeTargetRenderer(func(src *schema.AtmosVendorSource, index int) (string, error) {
		calls++
		if pushed {
			return "/outside/vpc", nil
		}
		return src.Targets[index].Path, nil
	})
	src := &schema.AtmosVendorSource{Component: "vpc", Targets: schema.AtmosVendorTargets{{Path: "vpc"}, {Path: "other"}}}

	first, err := render(src, 0)
	require.NoError(t, err)
	pushed = true
	again, err := render(src, 0)
	require.NoError(t, err)
	assert.Equal(t, "vpc", first)
	assert.Equal(t, first, again, "a later render must not change the decision")

	other, err := render(src, 1)
	require.NoError(t, err)
	assert.Equal(t, "/outside/vpc", other, "each target is rendered on its own")
	assert.Equal(t, 2, calls)
}

// TestSourceTargetsType_Anchor matches a relative target of a vendor manifest as placed under the
// directory pull resolves it against, and leaves other sources' full targets alone.
func TestSourceTargetsType_Anchor(t *testing.T) {
	manifest := filepath.Join("components", "terraform", "vendor.yaml")
	src := &schema.AtmosVendorSource{Component: "vpc", Targets: schema.AtmosVendorTargets{{Path: "vpc"}}}
	params := &UpdateParams{VendorFiles: []string{manifest}, Type: "terraform", TargetAnchor: "components/terraform"}

	matches := func(file string) bool {
		got, err := sourceMatchesFilter(file, src, params)
		require.NoError(t, err)
		return got
	}

	assert.True(t, matches(manifest), "a target next to the manifest lands under components/terraform")
	assert.False(t, matches(filepath.Join("components", "terraform", "vpc", "component.yaml")),
		"the anchor applies only to sources of the vendor manifests")
	params.TargetAnchor = ""
	assert.False(t, matches(manifest))
}

// TestForInvocationKeepsCallerParams runs each update with its own copy of params and a fresh
// render cache, so reusing params never carries a previous decision into the next update.
func TestForInvocationKeepsCallerParams(t *testing.T) {
	calls := 0
	params := &UpdateParams{RenderTarget: func(src *schema.AtmosVendorSource, index int) (string, error) {
		calls++
		return src.Targets[index].Path, nil
	}}
	src := &schema.AtmosVendorSource{Component: "vpc", Targets: schema.AtmosVendorTargets{{Path: "vpc"}}}

	first, err := params.forInvocation(nil)
	require.NoError(t, err)
	assert.Nil(t, params.renderTarget, "the caller's params are not changed")
	_, _ = first.targetRenderer()(src, 0)
	_, _ = first.targetRenderer()(src, 0)
	assert.Equal(t, 1, calls, "one invocation keeps its decision")

	nested, err := first.forInvocation(nil)
	require.NoError(t, err)
	_, _ = nested.targetRenderer()(src, 0)
	assert.Equal(t, 1, calls, "a nested call keeps the invocation's cache")

	second, err := params.forInvocation(nil)
	require.NoError(t, err)
	_, _ = second.targetRenderer()(src, 0)
	assert.Equal(t, 2, calls, "the next invocation starts a fresh cache")
}

// TestSourceTargetsType_UnresolvedRange returns the error of a target whose version range cannot be
// resolved, unless another target already matches the type.
func TestSourceTargetsType_UnresolvedRange(t *testing.T) {
	render := func(src *schema.AtmosVendorSource, index int) (string, error) {
		if path := src.Targets[index].Path; path != "unresolved" {
			return path, nil
		}
		return "", errUtils.ErrVendorTargetVersionUnresolved
	}
	filter := &typeFilter{componentType: "terraform", render: render}

	_, err := sourceTargetsType(&schema.AtmosVendorSource{Targets: schema.AtmosVendorTargets{{Path: "unresolved"}, {Path: "docs/vpc"}}}, filter)
	require.ErrorIs(t, err, errUtils.ErrVendorTargetVersionUnresolved)

	got, err := sourceTargetsType(&schema.AtmosVendorSource{Targets: schema.AtmosVendorTargets{{Path: "unresolved"}, {Path: "components/terraform/vpc"}}}, filter)
	require.NoError(t, err)
	assert.True(t, got)
}

// TestUpdateReportsUnresolvedTargetAsFailed reports a source the type filter cannot place as failed
// and leaves its manifest alone, while the other sources are still updated.
func TestUpdateReportsUnresolvedTargetAsFailed(t *testing.T) {
	file := writeUpdateFixture(t)
	render := func(src *schema.AtmosVendorSource, index int) (string, error) {
		if src.Component == "vpc" {
			return "", errUtils.ErrVendorTargetVersionUnresolved
		}
		return src.Targets[index].Path, nil
	}

	report, err := Update(nil, &UpdateParams{VendorFiles: []string{file}, Type: "terraform", RenderTarget: render, Lister: newFakeLister()})
	require.ErrorIs(t, err, errUtils.ErrVendorTargetVersionUnresolved)

	vpc := resultFor(report, "vpc")
	require.NotNil(t, vpc, "an unplaced source must not drop out of the report")
	assert.Equal(t, StatusFailed, vpc.Status)
	assert.NotEmpty(t, vpc.Reason)
	eks := resultFor(report, "eks")
	require.NotNil(t, eks)
	assert.Equal(t, StatusUpToDate, eks.Status)
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, updateFixture, string(content))
}

// TestUpdateRejectsMalformedEdition reports a malformed edition pin before any source is checked.
func TestUpdateRejectsMalformedEdition(t *testing.T) {
	config := &schema.AtmosConfiguration{Edition: "not-a-date"}

	_, err := UpdateContext(t.Context(), config, &UpdateParams{})
	require.Error(t, err)

	_, err = UpdateSourcesContext(t.Context(), config, nil, &UpdateParams{})
	require.Error(t, err)
}
