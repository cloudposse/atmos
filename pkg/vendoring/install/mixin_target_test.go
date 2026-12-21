package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMixinTargetStaysInsideTheStagingDirectory(t *testing.T) {
	staging := t.TempDir()
	for _, filename := range []string{"context.tf", filepath.Join("modules", "context.tf"), filepath.Join("a", "..", "context.tf")} {
		t.Run("inside "+filename, func(t *testing.T) {
			target, err := mixinTarget(staging, filename)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(staging, filename), target)
		})
	}
	for _, filename := range []string{".", "..", filepath.Join("..", "context.tf"), filepath.Join("a", "..", "..", "context.tf")} {
		t.Run("outside "+filename, func(t *testing.T) {
			_, err := mixinTarget(staging, filename)
			require.ErrorIs(t, err, ErrMixinFilenameOutsideComponent)
		})
	}
}

// TestInstallMixinRefusesAFilenameOutsideTheComponent proves a mixin filename that climbs out of
// the staging directory is rejected before anything is fetched, so neither the download nor a
// retry's cleanup of a failed attempt touches a directory Atmos does not own.
func TestInstallMixinRefusesAFilenameOutsideTheComponent(t *testing.T) {
	atmosConfig, componentPath, sourceFile := setupMixinInstallFixture(t, "context.tf", "# mixin\n")
	escaping := filepath.Join("..", "atmos-mixin-escape-test.tf")
	pkg := NewComponentVendorPackage(&ComponentPackageParams{
		Name:          "mixin " + sourceFile,
		URI:           sourceFile,
		ComponentPath: componentPath,
		PkgType:       PkgTypeRemote,
		IsMixin:       true,
		MixinFilename: escaping,
	})

	result, err := Install(atmosConfig, pkg, InstallOptions{})

	require.ErrorIs(t, errors.Join(err, result.Err), ErrMixinFilenameOutsideComponent)
	_, statErr := os.Stat(filepath.Join(os.TempDir(), "atmos-mixin-escape-test.tf"))
	assert.True(t, os.IsNotExist(statErr), "nothing may be written next to the staging directory")
	entries, readErr := os.ReadDir(componentPath)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "a refused mixin must not reach the component directory")
}
