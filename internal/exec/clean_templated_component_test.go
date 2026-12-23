package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tfclean "github.com/cloudposse/atmos/pkg/terraform/clean"
)

// TestCleanTemplatedMetadataComponent cleans the folder a templated `metadata.component` renders
// to on the stack's track, and leaves the same-named folder outside the track alone.
func TestCleanTemplatedMetadataComponent(t *testing.T) {
	root := writeTrackFixture(t, nil)
	atmosConfig := initTrackFixtureConfig(t, root)

	tracked := filepath.Join(root, "components", "terraform", "beta", "vpc", ".terraform")
	untracked := filepath.Join(root, "components", "terraform", "vpc", ".terraform")
	for _, dir := range []string{tracked, untracked} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte("{}"), 0o600))
	}

	service := tfclean.NewService(tfclean.NewExecAdapter(
		ProcessStacksForClean,
		ExecuteDescribeStacksForClean,
		GetGenerateFilenamesForComponent,
		CollectComponentsDirectoryObjectsForClean,
		ConstructTerraformComponentVarfileNameForClean,
		ConstructTerraformComponentPlanfileNameForClean,
		GetAllStacksComponentsPathsForClean,
	))
	require.NoError(t, service.Execute(&tfclean.Options{Component: "net", Stack: "beta", Force: true}, &atmosConfig))

	assert.NoDirExists(t, tracked, "the rendered track folder must be cleaned")
	assert.FileExists(t, filepath.Join(untracked, "terraform.tfstate"), "the folder outside the track must stay")
}
