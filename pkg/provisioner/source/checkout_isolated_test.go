package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckoutIsolatedInstallRollback(t *testing.T) {
	root := t.TempDir()
	p := sourcePublication{stage: filepath.Join(root, "stage"), target: filepath.Join(root, "live")}
	refreshWrite(t, p.target, "asset.yml", "old")
	refreshWrite(t, p.stage, "asset.yml", "new")
	p.rename = func(from, to string) error {
		if from == p.stage {
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	require.ErrorIs(t, p.replaceLegacyWorkdir(t.Context()), os.ErrPermission)
	requireCheckoutBytes(t, p.target, "asset.yml", "old")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, os.Remove(filepath.Join(p.stage, sourceFilesManifest)))
	require.ErrorIs(t, p.replaceLegacyWorkdir(ctx), context.Canceled)
	requireCheckoutBytes(t, p.target, "asset.yml", "old")
}
