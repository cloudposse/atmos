package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExtractComponentInfoFromPath_NestedBasePaths verifies that when one component
// type's base path contains another's, a path resolves to the type with the deepest
// (most specific) matching base path, regardless of the order types are checked in.
func TestExtractComponentInfoFromPath_NestedBasePaths(t *testing.T) {
	tmpDir := t.TempDir()
	componentsDir := filepath.Join(tmpDir, "components")
	helmfileBase := filepath.Join(componentsDir, "helmfile")
	require.NoError(t, os.MkdirAll(filepath.Join(helmfileBase, "app"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(componentsDir, "vpc"), 0o755))

	newConfig := func(terraformBasePath, terraformAbs string) *schema.AtmosConfiguration {
		return &schema.AtmosConfiguration{
			BasePath:                 tmpDir,
			TerraformDirAbsolutePath: terraformAbs,
			HelmfileDirAbsolutePath:  helmfileBase,
			Components: schema.Components{
				Terraform: schema.Terraform{BasePath: terraformBasePath},
				Helmfile:  schema.Helmfile{BasePath: filepath.Join("components", "helmfile")},
			},
		}
	}

	tests := []struct {
		name        string
		atmosConfig *schema.AtmosConfiguration
		path        string
		want        *ComponentInfo
	}{
		{
			name:        "helmfile component under a terraform base that contains it",
			atmosConfig: newConfig("components", componentsDir),
			path:        filepath.Join(helmfileBase, "app"),
			want:        &ComponentInfo{ComponentType: "helmfile", ComponentName: "app", FullComponent: "app"},
		},
		{
			name:        "helmfile component when the terraform base is the project root",
			atmosConfig: newConfig(".", tmpDir),
			path:        filepath.Join(helmfileBase, "app"),
			want:        &ComponentInfo{ComponentType: "helmfile", ComponentName: "app", FullComponent: "app"},
		},
		{
			name:        "terraform component outside the nested helmfile base still resolves to terraform",
			atmosConfig: newConfig("components", componentsDir),
			path:        filepath.Join(componentsDir, "vpc"),
			want:        &ComponentInfo{ComponentType: "terraform", ComponentName: "vpc", FullComponent: "vpc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractComponentInfoFromPath(tt.atmosConfig, tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestTryExtractComponentType_UnknownType verifies that a component type without a base path
// is reported as an error with no info and no base path, so it never competes in the
// deepest-base-path selection.
func TestTryExtractComponentType_UnknownType(t *testing.T) {
	tmpDir := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: tmpDir}

	info, basePath, err := tryExtractComponentType(atmosConfig, filepath.Join(tmpDir, "components", "x"), "no-such-type")

	require.Error(t, err)
	assert.Nil(t, info)
	assert.Empty(t, basePath)
}

// TestTryExtractComponentType_ReturnsMatchingBasePath verifies that the resolved base path is
// returned with the info, since the caller ranks matches by its length.
func TestTryExtractComponentType_ReturnsMatchingBasePath(t *testing.T) {
	tmpDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	helmfileBase := filepath.Join(tmpDir, "components", "helmfile")
	require.NoError(t, os.MkdirAll(filepath.Join(helmfileBase, "app"), 0o755))
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                tmpDir,
		HelmfileDirAbsolutePath: helmfileBase,
		Components:              schema.Components{Helmfile: schema.Helmfile{BasePath: filepath.Join("components", "helmfile")}},
	}

	info, basePath, err := tryExtractComponentType(atmosConfig, filepath.Join(helmfileBase, "app"), "helmfile")

	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "app", info.FullComponent)
	assert.Equal(t, helmfileBase, basePath)
}
