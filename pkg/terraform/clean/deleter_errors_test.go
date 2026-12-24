package clean

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

var errSimulatedDelete = errors.New("simulated delete failure")

// failDeletes makes every deletion of a path in fail return errSimulatedDelete.
func failDeletes(t *testing.T, fail ...string) {
	t.Helper()
	original := deletePath
	t.Cleanup(func() { deletePath = original })
	deletePath = func(fullPath, objectName string) error {
		for _, p := range fail {
			if fullPath == p {
				return errSimulatedDelete
			}
		}
		return original(fullPath, objectName)
	}
}

func writeFile(t *testing.T, path string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	return path
}

func TestDeleteFolders_ReturnsDeletionFailures(t *testing.T) {
	tempDir := t.TempDir()
	planfile := writeFile(t, filepath.Join(tempDir, "vpc", "dev.planfile"))
	varfile := writeFile(t, filepath.Join(tempDir, "vpc", "dev.tfvars.json"))
	failDeletes(t, planfile)

	folders := []Directory{{
		Name:     "vpc",
		FullPath: filepath.Join(tempDir, "vpc"),
		Files: []ObjectInfo{
			{FullPath: planfile, Name: "dev.planfile"},
			{FullPath: varfile, Name: "dev.tfvars.json"},
		},
	}}

	err := deleteFolders(folders, "vpc", &schema.AtmosConfiguration{BasePath: tempDir})
	require.ErrorIs(t, err, ErrDeletePath)
	require.ErrorIs(t, err, errSimulatedDelete)
	assert.Contains(t, err.Error(), "dev.planfile")
	assert.FileExists(t, planfile, "the failed file is left behind")
	assert.NoFileExists(t, varfile, "the other files are still deleted")
}

func TestDeleteFolders_PathAlreadyGoneIsNotAFailure(t *testing.T) {
	tempDir := t.TempDir()
	stateDir := filepath.Join(tempDir, "vpc", "terraform.tfstate.d")
	stackState := writeFile(t, filepath.Join(stateDir, "dev", "terraform.tfstate"))

	// The state folder is listed before a file inside it, so the file is gone by the time
	// it is reached.
	folders := []Directory{{
		Name:     "vpc",
		FullPath: filepath.Join(tempDir, "vpc"),
		Files: []ObjectInfo{
			{FullPath: stateDir, Name: "terraform.tfstate.d", IsDir: true},
			{FullPath: stackState, Name: "terraform.tfstate"},
		},
	}}

	require.NoError(t, deleteFolders(folders, "vpc", &schema.AtmosConfiguration{BasePath: tempDir}))
	assert.NoDirExists(t, stateDir)
}

func TestDeleteFolders_SymlinkIsSkippedNotAFailure(t *testing.T) {
	tempDir := t.TempDir()
	target := writeFile(t, filepath.Join(tempDir, "target.txt"))
	link := filepath.Join(tempDir, "vpc", "linked.tfvars.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links are not supported here: %v", err)
	}

	folders := []Directory{{
		Name:     "vpc",
		FullPath: filepath.Join(tempDir, "vpc"),
		Files:    []ObjectInfo{{FullPath: link, Name: "linked.tfvars.json"}},
	}}

	require.NoError(t, deleteFolders(folders, "vpc", &schema.AtmosConfiguration{BasePath: tempDir}))
	_, err := os.Lstat(link)
	require.NoError(t, err, "the symbolic link is not deleted")
	assert.FileExists(t, target)
}

func TestExecuteCleanDeletion_ReturnsTFDataDirFailure(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv(EnvTFDataDir, ".custom-terraform")
	componentDir := filepath.Join(tempDir, "vpc")
	dataDir := filepath.Join(componentDir, ".custom-terraform")
	writeFile(t, filepath.Join(dataDir, "terraform.tfstate"))
	failDeletes(t, dataDir)

	err := executeCleanDeletion(nil, []Directory{{Name: "vpc", FullPath: componentDir}}, "vpc", &schema.AtmosConfiguration{BasePath: tempDir})
	require.ErrorIs(t, err, ErrDeletePath)
	require.ErrorIs(t, err, errSimulatedDelete)
	assert.DirExists(t, dataDir)
}

func TestExecuteCleanDeletion_SuccessReturnsNil(t *testing.T) {
	tempDir := t.TempDir()
	planfile := writeFile(t, filepath.Join(tempDir, "vpc", "dev.planfile"))
	folders := []Directory{{
		Name:     "vpc",
		FullPath: filepath.Join(tempDir, "vpc"),
		Files:    []ObjectInfo{{FullPath: planfile, Name: "dev.planfile"}},
	}}

	require.NoError(t, executeCleanDeletion(folders, nil, "vpc", &schema.AtmosConfiguration{BasePath: tempDir}))
	assert.NoFileExists(t, planfile)
}

func TestDeletePath_InspectionFailureIsReturned(t *testing.T) {
	// A NUL byte makes Lstat fail with an error other than "not exist" on every platform.
	err := DeletePath("bad\x00path", "bad")
	require.ErrorIs(t, err, errUtils.ErrCleanDeletePath)
	require.ErrorIs(t, err, errUtils.ErrCleanInspectPath)
	assert.NotErrorIs(t, err, os.ErrNotExist)
}

func TestDeleteFolders_InspectionFailureIsReturnedAndLaterFilesAreDeleted(t *testing.T) {
	tempDir := t.TempDir()
	planfile := writeFile(t, filepath.Join(tempDir, "vpc", "dev.planfile"))

	folders := []Directory{{
		Name:     "vpc",
		FullPath: filepath.Join(tempDir, "vpc"),
		Files: []ObjectInfo{
			{FullPath: "bad\x00path", Name: "bad"},
			{FullPath: planfile, Name: "dev.planfile"},
		},
	}}

	err := deleteFolders(folders, "vpc", &schema.AtmosConfiguration{BasePath: tempDir})
	require.ErrorIs(t, err, ErrDeletePath)
	require.ErrorIs(t, err, errUtils.ErrCleanDeletePath)
	require.ErrorIs(t, err, errUtils.ErrCleanInspectPath)
	assert.NoFileExists(t, planfile, "files after the failed one are still deleted")
}

func TestDeleteCollectedPath_DisappearingDuringDeletionIsNotAFailure(t *testing.T) {
	tempDir := t.TempDir()
	planfile := writeFile(t, filepath.Join(tempDir, "dev.planfile"))

	original := deletePath
	t.Cleanup(func() { deletePath = original })
	deletePath = func(fullPath, _ string) error {
		// Simulate another process removing the file after the existence check.
		require.NoError(t, os.Remove(fullPath))
		_, err := os.Lstat(fullPath)
		return err
	}

	require.NoError(t, deleteCollectedPath(planfile, "dev.planfile"))
	assert.NoFileExists(t, planfile)
}

func TestDeleteCollectedPath_OtherDeletionFailureIsReturned(t *testing.T) {
	tempDir := t.TempDir()
	planfile := writeFile(t, filepath.Join(tempDir, "dev.planfile"))
	failDeletes(t, planfile)

	require.ErrorIs(t, deleteCollectedPath(planfile, "dev.planfile"), errSimulatedDelete)
}
