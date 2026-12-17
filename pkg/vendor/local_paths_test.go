package vendor_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendor"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
)

func TestVendorLocalFileURL(t *testing.T) {
	root := t.TempDir()
	for _, singleFile := range []bool{false, true} {
		path := filepath.Join(root, "source with spaces")
		if singleFile {
			path = filepath.Join(path, "main.tf")
			require.NoError(t, os.WriteFile(path, []byte("terraform {}"), 0o600))
		} else {
			require.NoError(t, os.Mkdir(path, 0o700))
		}
		uri := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
		st, err := vendor.DetermineSourceType(&uri, root)
		require.NoError(t, err)
		require.False(t, st.UseOciScheme)
		require.True(t, st.UseLocalFileSystem)
		require.Equal(t, singleFile, st.SourceIsLocalFile)
		require.Equal(t, path, uri)
	}
}

func TestVendorRelativeFileURL(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, parent := range []bool{false, true} {
		t.Run(fmt.Sprintf("parent=%t", parent), func(t *testing.T) {
			root := t.TempDir()
			manifestDir := filepath.Join(root, "manifest")
			require.NoError(t, os.Mkdir(manifestDir, 0o700))
			sourceRoot, host := manifestDir, "."
			if parent {
				sourceRoot, host = root, ".."
			}
			sourceDir := filepath.Join(sourceRoot, "source with spaces")
			require.NoError(t, os.Mkdir(sourceDir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte("terraform {}"), 0o600))
			for _, singleFile := range []bool{false, true} {
				path := "/source with spaces"
				expected := sourceDir
				if singleFile {
					path += "/main.tf"
					expected = filepath.Join(sourceDir, "main.tf")
				}
				uri := (&url.URL{Scheme: "file", Host: host, Path: path}).String()
				st, err := vendor.DetermineSourceType(&uri, manifestDir)
				require.NoError(t, err)
				require.False(t, st.UseOciScheme)
				require.True(t, st.UseLocalFileSystem)
				require.Equal(t, expected, uri)
				require.Equal(t, singleFile, st.SourceIsLocalFile)
				if singleFile {
					continue
				}
				target := filepath.Join(manifestDir, "installed")
				pkg := install.NewAtmosVendorPackage(&install.AtmosPackageParams{
					Name: "relative-source", URI: uri, TargetPath: target, PkgType: install.PkgTypeLocal,
					Source: schema.AtmosVendorSource{},
				})
				result, err := install.Install(&schema.AtmosConfiguration{BasePath: manifestDir}, pkg, install.InstallOptions{})
				require.NoError(t, err)
				require.NoError(t, result.Err)
				got, err := os.ReadFile(filepath.Join(target, "main.tf"))
				require.NoError(t, err)
				require.Equal(t, "terraform {}", string(got))
			}
		})
	}
}
