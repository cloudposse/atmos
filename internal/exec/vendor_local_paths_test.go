package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
)

func TestVendorAbsoluteTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "destination")
	for _, declared := range []string{target, "destination"} {
		packages, err := processTargets(&processTargetsParams{
			AtmosConfig:    &schema.AtmosConfiguration{},
			SourceBasePath: root,
			TargetBasePath: root,
			URI:            filepath.Join(root, "source"),
			PkgType:        install.PkgTypeLocal,
			Source:         &schema.AtmosVendorSource{Targets: schema.AtmosVendorTargets{{Path: declared}}},
		})
		require.NoError(t, err)
		require.Len(t, packages, 1)
		require.Equal(t, target, packages[0].Target())
	}
}

func TestVendorFixtureLocalSources(t *testing.T) {
	manifestDir, err := filepath.Abs(filepath.Join("..", "..", "tests", "fixtures", "scenarios", "vendor"))
	require.NoError(t, err)
	manifest, err := mergeVendorConfigFiles([]string{filepath.Join(manifestDir, "vendor.yaml")})
	require.NoError(t, err)
	checked := 0
	for _, source := range manifest.Spec.Sources {
		if source.Component != "test-components" && source.Component != "myapp2" {
			continue
		}
		checked++
		t.Run(source.Component, func(t *testing.T) {
			uri := source.Source
			st, err := vendor.DetermineSourceType(&uri, manifestDir)
			require.NoError(t, err)
			require.False(t, st.UseOciScheme)
			require.True(t, st.UseLocalFileSystem)
			require.False(t, st.SourceIsLocalFile)
			base := t.TempDir()
			target := filepath.Join(base, "component")
			pkg := install.NewAtmosVendorPackage(&install.AtmosPackageParams{
				Name: source.Component, URI: uri, TargetPath: target,
				PkgType: install.PkgTypeLocal, Source: source,
			})
			result, err := install.Install(&schema.AtmosConfiguration{BasePath: base}, pkg, install.InstallOptions{})
			require.NoError(t, err)
			require.NoError(t, result.Err)
			for _, name := range []string{"main.tf", "README.md"} {
				want, err := os.ReadFile(filepath.Join(uri, name))
				require.NoError(t, err)
				got, err := os.ReadFile(filepath.Join(target, name))
				require.NoError(t, err)
				require.Equal(t, string(want), string(got))
			}
		})
	}
	require.Equal(t, 2, checked)
}
