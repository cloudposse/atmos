package migration

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/stretchr/testify/require"
)

func TestPrivateInventory(t *testing.T) {
	dir := t.TempDir()
	i := &Inventory{Schema: protocol.Version, Source: Source{Name: "sites", Package: "example/sites", Version: "1.0.0"}, Organization: "example", Report: protocol.Report{Endpoint: "fixture://sites", Units: []protocol.Unit{{Kind: "site", ID: "s1", Name: "docs"}}, Complete: true}}
	require.NoError(t, Save(dir, "demo", i))
	path := filepath.Join(dir, ".atmos", "migrations", "demo", "inventory.json")
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(privateFile), info.Mode().Perm())
	}
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	i.Units = append(i.Units, i.Units[0])
	require.ErrorIs(t, Save(dir, "demo", i), ErrInvalid)
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, saved)
	require.ErrorIs(t, Decode([]byte(`{"password":"forbidden"}`), &protocol.Report{}), ErrInvalid)
	i.Units = i.Units[:1]
	i.Endpoint = "https://example.org?token=secret"
	require.ErrorIs(t, i.Normalize(), ErrInvalid)
	i.Endpoint = "fixture://sites"
	i.Complete = false
	require.ErrorIs(t, i.Normalize(), ErrInvalid)
	require.ErrorIs(t, Save(dir, "../escape", i), ErrInvalid)
	if runtime.GOOS != "windows" {
		i.Complete = true
		other := t.TempDir()
		require.NoError(t, os.Symlink(dir, filepath.Join(other, ".atmos")))
		require.ErrorIs(t, Save(other, "demo", i), ErrInvalid)
	}
}
