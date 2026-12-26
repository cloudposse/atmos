package vendor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestResolveVendorTargetBasePath covers which root relative `targets` are anchored to, depending on
// whether atmos.yaml declares the vendor manifest location via `vendor.base_path`.
func TestResolveVendorTargetBasePath(t *testing.T) {
	tests := []struct {
		name                 string
		basePath             string
		atmosConfig          *schema.AtmosConfiguration
		vendorConfigFileName string
		expected             string
	}{
		{
			// The reported bug: with `vendor.base_path` pointing at a manifest in a config
			// directory, relative targets must resolve against the Atmos `base_path`, not against
			// the directory holding vendor.yaml.
			name:     "vendor.base_path configured resolves targets against the Atmos base path",
			basePath: filepath.Join("repo", "root"),
			atmosConfig: &schema.AtmosConfiguration{
				Vendor: schema.Vendor{BasePath: filepath.Join("config", "vendor.yaml")},
			},
			vendorConfigFileName: filepath.Join("repo", "root", "config", "vendor.yaml"),
			expected:             filepath.Join("repo", "root"),
		},
		{
			name:     "absolute vendor.base_path still resolves targets against the Atmos base path",
			basePath: filepath.Join("repo", "root"),
			atmosConfig: &schema.AtmosConfiguration{
				Vendor: schema.Vendor{BasePath: filepath.Join("elsewhere", "vendor.yaml")},
			},
			vendorConfigFileName: filepath.Join("elsewhere", "vendor.yaml"),
			expected:             filepath.Join("repo", "root"),
		},
		{
			// No `vendor.base_path`: the manifest was discovered next to the working directory, so
			// targets stay relative to the manifest itself.
			name:                 "vendor.base_path not configured keeps targets relative to the manifest",
			basePath:             filepath.Join("repo", "root"),
			atmosConfig:          &schema.AtmosConfiguration{},
			vendorConfigFileName: filepath.Join("some", "dir", "vendor.yaml"),
			expected:             filepath.Join("some", "dir"),
		},
		{
			name: "empty Atmos base path keeps targets relative to the manifest",
			atmosConfig: &schema.AtmosConfiguration{
				Vendor: schema.Vendor{BasePath: "vendor.yaml"},
			},
			vendorConfigFileName: filepath.Join("some", "dir", "vendor.yaml"),
			expected:             filepath.Join("some", "dir"),
		},
		{
			name:                 "nil Atmos config keeps targets relative to the manifest",
			basePath:             "ignored",
			atmosConfig:          nil,
			vendorConfigFileName: filepath.Join("some", "dir", "vendor.yaml"),
			expected:             filepath.Join("some", "dir"),
		},
		{
			name:     "manifest alongside atmos.yaml resolves to the same directory as before",
			basePath: ".",
			atmosConfig: &schema.AtmosConfiguration{
				Vendor: schema.Vendor{BasePath: "./vendor.yaml"},
			},
			vendorConfigFileName: "vendor.yaml",
			expected:             ".",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResolveTargetBasePath(tt.atmosConfig, tt.basePath, tt.vendorConfigFileName, true))
		})
	}

	// Editions pinned before the vendor.relative_path_anchors change keep every relative target next to the
	// manifest, including the reported layout.
	t.Run("earlier edition keeps targets relative to the manifest", func(t *testing.T) {
		for _, tt := range tests {
			assert.Equal(t, filepath.Dir(tt.vendorConfigFileName),
				ResolveTargetBasePath(tt.atmosConfig, tt.basePath, tt.vendorConfigFileName, false), tt.name)
		}
	})
}

// TestRootManifestSources verifies root sources lose per-file provenance in a copy, so each file of a
// directory-valued vendor.base_path keeps the root anchor, without mutating the caller's slice.
func TestRootManifestSources(t *testing.T) {
	original := []schema.AtmosVendorSource{
		{Component: "vpc", BasePath: filepath.Join("project", "vendor")},
		{Component: "eks", BasePath: filepath.Join("project", "vendor")},
	}

	roots := RootManifestSources(original)

	require.Len(t, roots, 2)
	assert.Equal(t, "vpc", roots[0].Component)
	assert.Empty(t, roots[0].BasePath)
	assert.Equal(t, "eks", roots[1].Component)
	assert.Empty(t, roots[1].BasePath)
	assert.Equal(t, filepath.Join("project", "vendor"), original[0].BasePath, "the caller's sources must not be modified")
	assert.Equal(t, filepath.Join("project", "vendor"), original[1].BasePath, "the caller's sources must not be modified")
	assert.Nil(t, RootManifestSources(nil))
}

// TestAnchorSourcesToRootManifest verifies the earlier-edition path: every source, imported or not,
// falls back to the root manifest's directory.
func TestAnchorSourcesToRootManifest(t *testing.T) {
	rootDir := filepath.Join("repo", "root")
	sources := []schema.AtmosVendorSource{
		{Component: "mid", BasePath: filepath.Join(rootDir, "vendor")},
		{Component: "root"},
	}

	AnchorSourcesToRootManifest(sources)

	assert.Equal(t, rootDir, ResolveSourceBasePath(&sources[0], rootDir))
	assert.Equal(t, rootDir, ResolveSourceBasePath(&sources[1], rootDir))
}

// TestResolveVendorSourceBasePath covers which directory a relative local `source` is anchored to
// once sources from imported manifests have been merged into one flat list.
func TestResolveVendorSourceBasePath(t *testing.T) {
	rootDir := filepath.Join("repo", "root")
	importDir := filepath.Join("repo", "root", "vendor", "nested")

	tests := []struct {
		name     string
		source   *schema.AtmosVendorSource
		expected string
	}{
		{
			// The gap CodeRabbit flagged: an imported manifest's source must anchor to that
			// manifest, not to the root manifest that imported it.
			name:     "source carries the declaring manifest's directory",
			source:   &schema.AtmosVendorSource{Component: "vpc", BasePath: importDir},
			expected: importDir,
		},
		{
			name:     "source without provenance falls back to the root manifest directory",
			source:   &schema.AtmosVendorSource{Component: "vpc"},
			expected: rootDir,
		},
		{
			name:     "nil source falls back to the root manifest directory",
			source:   nil,
			expected: rootDir,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResolveSourceBasePath(tt.source, rootDir))
		})
	}
}

// TestResolveVendorTargetPath covers how a single target path is anchored to the target base path.
func TestResolveVendorTargetPath(t *testing.T) {
	// Derive the absolute target from t.TempDir(): a separator-rooted path like `\opt\vendored\vpc`
	// is NOT absolute on Windows (filepath.IsAbs requires a volume name), which would silently turn
	// this into a relative-path test there.
	absTarget := filepath.Join(t.TempDir(), "vendored", "vpc")
	require.True(t, filepath.IsAbs(absTarget), "the test needs a platform-absolute target path")

	tests := []struct {
		name           string
		targetBasePath string
		target         string
		expected       string
	}{
		{
			name:           "relative target is joined to the target base path",
			targetBasePath: filepath.Join("repo", "root"),
			target:         filepath.Join("components", "terraform", "vpc"),
			expected:       filepath.Join("repo", "root", "components", "terraform", "vpc"),
		},
		{
			// `targets` documents support for absolute paths; joining them to the base path would
			// nest them under it instead.
			name:           "absolute target is used as-is",
			targetBasePath: filepath.Join("repo", "root"),
			target:         absTarget,
			expected:       absTarget,
		},
		{
			name:           "empty target base path leaves the target unchanged",
			targetBasePath: "",
			target:         filepath.Join("components", "terraform", "vpc"),
			expected:       filepath.Join("components", "terraform", "vpc"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResolveTargetPath(tt.targetBasePath, tt.target))
		})
	}
}

func TestDetermineSourceType(t *testing.T) {
	root := t.TempDir()
	manifestDir := filepath.Join(root, "manifest")
	require.NoError(t, os.Mkdir(manifestDir, 0o700))
	localFile := filepath.Join(root, "source.tf")
	require.NoError(t, os.WriteFile(localFile, nil, 0o600))

	for _, tt := range []struct {
		name    string
		source  string
		wantURI string
		want    SourceType
	}{
		{"OCI", "oci://example.com/module", "example.com/module", SourceType{UseOciScheme: true}},
		{"remote", "https://example.com/module", "https://example.com/module", SourceType{}},
		{"directory", ".", manifestDir, SourceType{UseLocalFileSystem: true}},
		{"file in parent", filepath.Join("..", "source.tf"), localFile, SourceType{UseLocalFileSystem: true, SourceIsLocalFile: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			uri := tt.source
			got, err := DetermineSourceType(&uri, manifestDir)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantURI, uri)
		})
	}

	for _, source := range []string{filepath.Join("..", "missing"), "https://example.com/%zz"} {
		uri := source
		_, err := DetermineSourceType(&uri, manifestDir)
		require.Error(t, err)
		assert.Equal(t, source, uri)
	}
}

// TestFilterTargetAnchor returns the directory pull places relative targets under, relative to
// the Atmos base path.
func TestFilterTargetAnchor(t *testing.T) {
	base := t.TempDir()
	manifest := filepath.Join(base, "components", "terraform", "vendor.yaml")

	anchor, err := FilterTargetAnchor(&schema.AtmosConfiguration{BasePathAbsolute: base}, manifest)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform", anchor, "targets land next to the root manifest")

	anchor, err = FilterTargetAnchor(&schema.AtmosConfiguration{BasePath: base}, manifest)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform", anchor, "the base path is used when no absolute one is set")

	located := &schema.AtmosConfiguration{BasePathAbsolute: base, Vendor: schema.Vendor{BasePath: "components/terraform/vendor.yaml"}}
	anchor, err = FilterTargetAnchor(located, manifest)
	require.NoError(t, err)
	assert.Equal(t, ".", anchor, "vendor.base_path anchors targets to the Atmos base path")

	located.Edition = "2026-01-01"
	anchor, err = FilterTargetAnchor(located, manifest)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform", anchor, "earlier editions keep the root manifest's directory")

	anchor, err = FilterTargetAnchor(&schema.AtmosConfiguration{BasePathAbsolute: filepath.Join(base, "project")}, manifest)
	require.NoError(t, err)
	assert.Empty(t, anchor, "a directory outside the base path has no anchor")

	_, err = FilterTargetAnchor(&schema.AtmosConfiguration{BasePathAbsolute: base, Edition: "not-a-date"}, manifest)
	require.Error(t, err)
}
