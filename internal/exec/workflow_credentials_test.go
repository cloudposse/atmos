package exec

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkflowCredentialFilesConcurrentAllocation(t *testing.T) {
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, t.TempDir())
	}
	var files workflowCredentialFiles
	var result error
	defer files.cleanup(&result)
	var group sync.WaitGroup
	var paths [8]string
	var errs [8]error
	for i := range paths {
		group.Go(func() { paths[i], errs[i] = files.allocate() })
	}
	group.Wait()
	for i, path := range paths {
		require.NoError(t, errs[i])
		require.Equal(t, paths[0], path)
		require.DirExists(t, path)
	}
	files.cleanup(&result)
	require.NoError(t, result)
	require.NoDirExists(t, paths[0])
}
