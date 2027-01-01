package vendor

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels: the tests below rely on these hidden and user-facing fields.
var (
	_ = schema.AtmosVendorSpec{Settings: &schema.AtmosVendorSettings{BasePath: ""}}
	_ = schema.AtmosVendorSource{TargetBasePath: "", TargetBasePathManifest: ""}
)

func TestManifestTargetBasePath(t *testing.T) {
	tests := []struct {
		name string
		spec *schema.AtmosVendorSpec
		want string
	}{
		{name: "nil spec", spec: nil, want: ""},
		{name: "no settings", spec: &schema.AtmosVendorSpec{}, want: ""},
		{name: "empty base_path", spec: &schema.AtmosVendorSpec{Settings: &schema.AtmosVendorSettings{}}, want: ""},
		{name: "blank base_path is unset", spec: &schema.AtmosVendorSpec{Settings: &schema.AtmosVendorSettings{BasePath: "  "}}, want: ""},
		{name: "trims surrounding space", spec: &schema.AtmosVendorSpec{Settings: &schema.AtmosVendorSettings{BasePath: " components/terraform "}}, want: "components/terraform"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ManifestTargetBasePath(tt.spec))
		})
	}
}

func TestSetSourceTargetBasePath(t *testing.T) {
	manifest := filepath.Join("repo", "vendor.yaml")

	sources := []schema.AtmosVendorSource{{Component: "vpc"}, {Component: "rds", TargetBasePath: "stale", TargetBasePathManifest: "stale.yaml"}}
	SetSourceTargetBasePath(sources, "components/terraform", manifest)
	assert.Equal(t, "components/terraform", sources[0].TargetBasePath)
	assert.Equal(t, manifest, sources[0].TargetBasePathManifest)
	assert.Equal(t, "components/terraform", sources[1].TargetBasePath)
	assert.Equal(t, manifest, sources[1].TargetBasePathManifest)

	// A manifest without the setting clears any value and records no manifest.
	SetSourceTargetBasePath(sources, "", manifest)
	assert.Empty(t, sources[0].TargetBasePath)
	assert.Empty(t, sources[0].TargetBasePathManifest)
	assert.Empty(t, sources[1].TargetBasePath)
	assert.Empty(t, sources[1].TargetBasePathManifest)
}

func TestResolveSourceTargetPath(t *testing.T) {
	root := t.TempDir()
	absBase := filepath.Join(t.TempDir(), "vendored")
	absTarget := filepath.Join(t.TempDir(), "elsewhere", "vpc")

	tests := []struct {
		name           string
		targetBasePath string
		sourceBasePath string
		target         string
		want           string
	}{
		{
			name:           "no setting keeps the existing anchor",
			targetBasePath: root,
			target:         "vpc",
			want:           filepath.Join(root, "vpc"),
		},
		{
			name:           "relative base_path is resolved against the target anchor",
			targetBasePath: root,
			sourceBasePath: "components/terraform",
			target:         "vpc/2.1.0",
			want:           filepath.Join(root, "components", "terraform", "vpc", "2.1.0"),
		},
		{
			name:           "absolute base_path is used as-is",
			targetBasePath: root,
			sourceBasePath: absBase,
			target:         "vpc",
			want:           filepath.Join(absBase, "vpc"),
		},
		{
			name:           "absolute target ignores base_path",
			targetBasePath: root,
			sourceBasePath: "components/terraform",
			target:         absTarget,
			want:           absTarget,
		},
		{
			name:           "dot base_path places targets at the anchor",
			targetBasePath: root,
			sourceBasePath: ".",
			target:         "vpc",
			want:           filepath.Join(root, "vpc"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ResolveSourceTargetPath(tt.targetBasePath, tt.sourceBasePath, tt.target))
		})
	}
}

func TestTargetDisplayPath(t *testing.T) {
	absTarget := filepath.Join(t.TempDir(), "vpc")

	assert.Equal(t, "vpc", TargetDisplayPath("", "vpc"))
	assert.Equal(t, "components/terraform/vpc/1.0.0", TargetDisplayPath("components/terraform", "vpc/1.0.0"))
	assert.Equal(t, absTarget, TargetDisplayPath("components/terraform", absTarget))
}

func TestIgnoreTargetBasePaths(t *testing.T) {
	a := filepath.Join("repo", "a.yaml")
	b := filepath.Join("repo", "b.yaml")
	sources := []schema.AtmosVendorSource{
		{Component: "one", TargetBasePath: "components/terraform", TargetBasePathManifest: b},
		{Component: "two", TargetBasePath: "components/terraform", TargetBasePathManifest: b},
		{Component: "three", TargetBasePath: "components/helmfile", TargetBasePathManifest: a},
		{Component: "four"},
	}

	manifests := IgnoreTargetBasePaths(sources)

	// One entry per manifest, sorted.
	assert.Equal(t, []string{a, b}, manifests)
	for i := range sources {
		assert.Empty(t, sources[i].TargetBasePath, sources[i].Component)
		assert.Empty(t, sources[i].TargetBasePathManifest, sources[i].Component)
	}

	assert.Empty(t, IgnoreTargetBasePaths([]schema.AtmosVendorSource{{Component: "none"}}))
}

func TestTargetBasePathEnabled(t *testing.T) {
	date := targetBasePathEditionDate()
	require.NotEmpty(t, date, "the journal must record the %s transition", TargetBasePathBehavior)

	tests := []struct {
		name    string
		config  *schema.AtmosConfiguration
		want    bool
		wantErr bool
	}{
		{name: "nil configuration selects the new behavior", config: nil, want: true},
		{name: "unpinned project selects the new behavior", config: &schema.AtmosConfiguration{}, want: true},
		{name: "pin on the transition date selects the new behavior", config: &schema.AtmosConfiguration{Edition: date}, want: true},
		{name: "pin before the transition keeps ignoring the setting", config: &schema.AtmosConfiguration{Edition: "2026-12-21"}, want: false},
		{name: "malformed pin is an error", config: &schema.AtmosConfiguration{Edition: "not-a-date"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := TargetBasePathEnabled(tt.config)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTargetBasePathBehaviorIsJournaled(t *testing.T) {
	found := false
	for _, entry := range edition.Journal() {
		if entry.Key == TargetBasePathBehavior {
			found = true
			assert.Equal(t, edition.KindBehavior, entry.Kind)
		}
	}
	assert.True(t, found)
}

func TestApplyTargetBasePathEdition(t *testing.T) {
	manifest := filepath.Join("repo", "vendor.yaml")
	newSources := func() []schema.AtmosVendorSource {
		return []schema.AtmosVendorSource{{Component: "vpc", TargetBasePath: "components/terraform", TargetBasePathManifest: manifest}}
	}

	t.Run("current edition keeps the setting", func(t *testing.T) {
		sources := newSources()
		require.NoError(t, ApplyTargetBasePathEdition(&schema.AtmosConfiguration{}, sources))
		assert.Equal(t, "components/terraform", sources[0].TargetBasePath)
	})

	t.Run("earlier edition clears the setting", func(t *testing.T) {
		sources := newSources()
		require.NoError(t, ApplyTargetBasePathEdition(&schema.AtmosConfiguration{Edition: "2026-12-01"}, sources))
		assert.Empty(t, sources[0].TargetBasePath)
		assert.Empty(t, sources[0].TargetBasePathManifest)
	})

	t.Run("malformed pin is an error and leaves the sources unchanged", func(t *testing.T) {
		sources := newSources()
		require.Error(t, ApplyTargetBasePathEdition(&schema.AtmosConfiguration{Edition: "bogus"}, sources))
		assert.Equal(t, "components/terraform", sources[0].TargetBasePath)
	})
}
