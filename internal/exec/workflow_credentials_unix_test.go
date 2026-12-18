//go:build !windows

package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// A failed removal must not be cached: a later cleanup retries and succeeds.
func TestWorkflowCredentialFilesRetriesFailedRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, t.TempDir())
	}
	var files workflowCredentialFiles
	dir, err := files.allocate()
	require.NoError(t, err)
	locked := filepath.Join(dir, "aws")
	require.NoError(t, os.Mkdir(locked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(locked, "credentials"), nil, 0o600))
	require.NoError(t, os.Chmod(locked, 0o500))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	var first error
	files.cleanup(&first)
	require.ErrorIs(t, first, errUtils.ErrRemoveDirectory)
	require.DirExists(t, dir)

	require.NoError(t, os.Chmod(locked, 0o700))
	var second error
	files.cleanup(&second)
	require.NoError(t, second)
	require.NoDirExists(t, dir)
}
