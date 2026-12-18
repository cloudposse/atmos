package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestCheckoutDirectoryRollback(t *testing.T) {
	p := sourcePublication{policy: verifiedCheckout, target: t.TempDir(), stage: t.TempDir(), backup: t.TempDir(), rename: os.Rename}
	require.NoError(t, os.MkdirAll(filepath.Join(p.stage, "files", "empty"), 0o700))
	refreshWrite(t, p.target, "asset.yml", "old")
	require.Error(t, p.publish(t.Context(), []string{"asset.yml"}, map[string]bool{"asset.yml": true}))
	require.NoDirExists(t, filepath.Join(p.target, "files"))
	requireCheckoutBytes(t, p.target, "asset.yml", "old")
}

func TestCheckoutPathErrors(t *testing.T) {
	root := t.TempDir()
	p := sourcePublication{stage: filepath.Join(root, "missing"), target: root, policy: verifiedCheckout}
	err := p.publishDirectories()
	require.ErrorIs(t, err, errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = generationInventory(root)
	require.ErrorIs(t, err, errUtils.ErrFileOperation)
	require.ErrorIs(t, err, os.ErrNotExist)
	err = checkGeneratedFile(root, "invalid\x00name", nil)
	require.ErrorIs(t, err, errUtils.ErrFileOperation)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
}
