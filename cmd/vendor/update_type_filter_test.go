package vendor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendoring"
	"github.com/cloudposse/atmos/pkg/vendoring/concurrency"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
	"github.com/cloudposse/atmos/pkg/vendoring/lockfile"
	"github.com/cloudposse/atmos/pkg/vendoring/version"
)

// tagLister is a version.RemoteLister with fixed tags or a fixed error.
type tagLister struct {
	tags []string
	err  error
}

func (l tagLister) ListTags(context.Context, string) ([]string, error) { return l.tags, l.err }

func rendererFor(t *testing.T, lister version.RemoteLister) vendoring.TargetRenderer {
	t.Helper()
	return vendorTargetRenderer(t.Context(), &targetRendererParams{config: &schema.AtmosConfiguration{BasePath: t.TempDir()}, lock: lockfile.New(), lister: lister})
}

// TestVendorTargetRenderer renders a target with the template data pull uses, preferring the
// target's own version and resolving a range to the version a pull would use.
func TestVendorTargetRenderer(t *testing.T) {
	const git = "github.com/cloudposse/terraform-aws-vpc.git?ref={{ .Version }}"
	online := tagLister{tags: []string{"1.0.0", "1.2.3", "2.0.0"}}
	offline := tagLister{err: assert.AnError}
	tests := []struct {
		name    string
		source  string
		target  schema.AtmosVendorTarget
		lister  tagLister
		want    string
		wantErr error
	}{
		{name: "exact version", source: git, target: schema.AtmosVendorTarget{Path: "components/terraform/{{ .Component }}/{{ .Version }}"}, lister: offline, want: "components/terraform/vpc/1.2.0"},
		{name: "target version", source: git, target: schema.AtmosVendorTarget{Path: "{{ .Component }}-{{ .Version }}", Version: "2.0.0"}, lister: offline, want: "vpc-2.0.0"},
		{name: "range decides the template branch", source: git, target: schema.AtmosVendorTarget{Path: `{{ if eq .Version "1.2.3" }}/repo/generated/vpc{{ else }}vpc{{ end }}`, Version: "^1.0.0"}, lister: online, want: "/repo/generated/vpc"},
		{name: "range without a template needs no lookup", source: git, target: schema.AtmosVendorTarget{Path: "vpc", Version: "^1.0.0"}, lister: offline, want: "vpc"},
		{name: "range that cannot be resolved", source: git, target: schema.AtmosVendorTarget{Path: "{{ .Version }}", Version: "^1.0.0"}, lister: offline, wantErr: errUtils.ErrVendorTargetVersionUnresolved},
		{name: "range on a non-Git source", source: "oci://ghcr.io/cloudposse/vpc", target: schema.AtmosVendorTarget{Path: "{{ .Version }}", Version: "^1.0.0"}, lister: online, wantErr: install.ErrVersionRangeRequiresGitSource},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &schema.AtmosVendorSource{Component: "vpc", Source: tt.source, Version: "1.2.0", Targets: schema.AtmosVendorTargets{tt.target}}
			got, err := rendererFor(t, tt.lister)(src, 0)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	broken := &schema.AtmosVendorSource{Component: "vpc", Version: "1.2.0", Targets: schema.AtmosVendorTargets{{Path: "{{ .Missing.Field }}"}}}
	_, err := rendererFor(t, offline)(broken, 0)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errUtils.ErrVendorTargetVersionUnresolved, "a broken template is not an unresolved range")
}

// TestTypeFilterRenderer reads the lock once: an unreadable lock fails the update up front, and a
// lock that becomes unreadable later no longer matters.
func TestTypeFilterRenderer(t *testing.T) {
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: dir}
	config.Vendor.LockFile = filepath.Join(dir, "vendor.lock.yaml")
	src := &schema.AtmosVendorSource{
		Component: "vpc", Source: "github.com/cloudposse/terraform-aws-vpc", Version: "^1.0.0",
		Targets: schema.AtmosVendorTargets{{Path: "components/terraform/{{ .Component }}/{{ .Version }}"}},
	}
	_, _, err := install.ResolveEffectiveVersionContext(t.Context(), &install.ResolveEffectiveVersionInputs{
		AtmosConfig: config, Name: src.Component, Source: src.Source, RawVersion: src.Version, Lister: tagLister{tags: []string{"1.4.0"}},
	})
	require.NoError(t, err)

	render, err := typeFilterRenderer(t.Context(), config, "terraform", false)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(config.Vendor.LockFile, []byte("version: [not, a, number"), 0o600))
	got, err := render(src, 0)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform/vpc/1.4.0", got)

	_, err = typeFilterRenderer(t.Context(), config, "terraform", false)
	require.ErrorIs(t, err, lockfile.ErrParseVendorLock)
	render, err = typeFilterRenderer(t.Context(), config, "", false)
	require.NoError(t, err, "an update without --type does not read the lock")
	assert.Nil(t, render)
}

// TestRunVendorPull_ChecksTheUpdatedSource pulls the source an update checked, and refuses one
// that replaced it in the manifest after the update.
func TestRunVendorPull_ChecksTheUpdatedSource(t *testing.T) {
	const manifest = `apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  settings:
    base_path: components/terraform
  sources:
    - component: vpc
      source: "%s"
      targets: [vpc]
`
	for _, component := range []string{"", "vpc"} {
		for _, replaced := range []bool{false, true} {
			t.Run("component="+component+map[bool]string{true: " replaced"}[replaced], func(t *testing.T) {
				root, err := filepath.EvalSymlinks(concurrentVendorRoot(t))
				require.NoError(t, err)
				t.Setenv("ATMOS_BASE_PATH", root)
				setupVendorUICapture(t)
				write := func(content string) {
					source := filepath.ToSlash(t.TempDir())
					require.NoError(t, os.WriteFile(filepath.Join(source, "main.tf"), []byte(content), 0o600))
					require.NoError(t, os.WriteFile(filepath.Join(root, DefaultVendorManifest), []byte(strings.Replace(manifest, "%s", source, 1)), 0o600))
				}
				write("checked")
				config := &schema.AtmosConfiguration{BasePath: root}
				report, err := runRepoWideUpdate(viper.New(), repoWideUpdateParams{config: config, typeChanged: true, componentType: "terraform"})
				require.NoError(t, err)
				require.Len(t, report.Results, 1)
				if replaced {
					write("replacement")
				}

				cmd := newVendorPullTestCmd()
				cmd.Flags().Int(concurrency.Flag, 0, "")
				if component != "" {
					require.NoError(t, cmd.Flags().Set("component", component))
				}
				err = runVendorPull(cmd, nil, report, vendorPullParams{component: component})

				installed := filepath.Join(root, "components", "terraform", "vpc", "main.tf")
				if replaced {
					require.ErrorIs(t, err, errUtils.ErrVendorSourceChanged)
					assert.NoFileExists(t, installed)
					return
				}
				require.NoError(t, err)
				content, err := os.ReadFile(installed)
				require.NoError(t, err)
				assert.Equal(t, "checked", string(content))
			})
		}
	}
}

// TestTypeFilterAnchor computes the anchor only for a --type update of a vendor manifest.
func TestTypeFilterAnchor(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: base}
	manifest := filepath.Join(base, "components", "terraform", "vendor.yaml")

	anchor, err := typeFilterAnchor(config, "terraform", manifest, true)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform", anchor)

	anchor, err = typeFilterAnchor(config, "", manifest, true)
	require.NoError(t, err)
	assert.Empty(t, anchor, "no type filter")

	anchor, err = typeFilterAnchor(config, "terraform", "", false)
	require.NoError(t, err)
	assert.Empty(t, anchor, "no vendor manifest")

	_, err = typeFilterAnchor(&schema.AtmosConfiguration{BasePathAbsolute: base, Edition: "not-a-date"}, "terraform", manifest, true)
	require.Error(t, err, "a malformed edition pin is reported")
}
