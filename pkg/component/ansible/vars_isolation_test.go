package ansible

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPrivatePlaybookVariables(t *testing.T) {
	checkout := t.TempDir()
	info := &schema.ConfigAndStacksInfo{ContextPrefix: "dev", Component: "demo", ComponentVarsSection: map[string]any{"secret": "synthetic-value"}}
	original := constructVarfilePath(checkout, info)
	require.NoError(t, os.WriteFile(original, []byte("authored"), 0o600))
	seen := map[string]bool{}
	for _, outcome := range []error{nil, os.ErrPermission, context.Canceled} {
		ctx, cancel := context.WithCancel(t.Context())
		var dir string
		err := withPlaybookVars(ctx, checkout, info, func(file string) error {
			dir = filepath.Dir(file)
			require.False(t, seen[dir])
			seen[dir] = true
			require.True(t, filepath.IsAbs(file))
			relative, relErr := filepath.Rel(checkout, file)
			require.False(t, relErr == nil && filepath.IsLocal(relative))
			data, readErr := os.ReadFile(file)
			require.NoError(t, readErr)
			require.Contains(t, string(data), "synthetic-value")
			if runtime.GOOS != "windows" {
				stat, statErr := os.Stat(file)
				require.NoError(t, statErr)
				require.Equal(t, os.FileMode(0o600), stat.Mode().Perm())
			}
			if errors.Is(outcome, context.Canceled) {
				cancel()
				return ctx.Err()
			}
			return outcome
		})
		cancel()
		require.ErrorIs(t, err, outcome)
		require.NotEmpty(t, dir)
		require.NoDirExists(t, dir)
		contents, err := os.ReadFile(original)
		require.NoError(t, err)
		require.Equal(t, "authored", string(contents))
	}
}
