//go:build !windows

package terraform

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func makePublic(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.Chmod(path, 0o644))
}
