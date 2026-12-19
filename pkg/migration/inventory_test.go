package migration

import (
	"encoding/json"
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

func TestReopenProtectedInventory(t *testing.T) {
	base := t.TempDir()
	i := &Inventory{Schema: protocol.Version, Source: Source{Name: "sites", Package: "example/sites", Version: "1"}, Organization: "example", Report: protocol.Report{Endpoint: "fixture://sites", Units: []protocol.Unit{{Kind: "site", ID: "one", Name: "docs"}}, Gaps: []protocol.Gap{{Scope: "one", Code: "unknown"}}}}
	_, err := Load(base, "demo")
	require.Error(t, err)
	require.NoError(t, Save(base, "demo", i))
	got, err := Load(base, "demo")
	require.NoError(t, err)
	require.Equal(t, i, got)
	path := filepath.Join(base, ".atmos", "migrations", "demo", "inventory.json")
	for _, data := range []string{"invalid", `{"schema":1}`, `{"secret":true}`} {
		require.NoError(t, os.WriteFile(path, []byte(data), privateFile))
		_, err = Load(base, "demo")
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.NoError(t, os.Remove(path))
	_, err = Load(base, "demo")
	require.Error(t, err)
	i.Gaps[0].Scope = "../unsafe"
	require.ErrorIs(t, i.Normalize(), ErrInvalid)
	i.Gaps[0].Scope = "one"
	for _, bad := range []protocol.Unit{{Status: "invalid/"}, {NoState: true, Revision: "sv"}, {Tags: []string{"bad/tag"}}} {
		bad.Name, bad.ID, bad.Kind = "docs", "one", "site"
		i.Units[0] = bad
		require.ErrorIs(t, i.Normalize(), ErrInvalid)
	}
}

func TestInvalidStorageRoot(t *testing.T) {
	base := t.TempDir()
	_, err := storage(base, "../bad", false)
	require.ErrorIs(t, err, ErrInvalid)
	require.NoError(t, os.WriteFile(filepath.Join(base, ".atmos"), nil, privateFile))
	_, err = storage(base, "demo", true)
	require.Error(t, err)
}

func TestEvidenceEnvelope(t *testing.T) {
	payload := make([]byte, 13<<20)
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var got []byte
	require.ErrorIs(t, Decode(raw, &got), ErrInvalid)
	require.NoError(t, DecodeEvidence(raw, &got))
	require.Equal(t, payload, got)
	require.ErrorIs(t, DecodeEvidence([]byte(`{"unknown":true}`), &struct{}{}), ErrInvalid)
	require.ErrorIs(t, DecodeEvidence(make([]byte, protocol.MaxEvidenceSize+1), &got), ErrInvalid)
}

func TestProjectDisplayName(t *testing.T) {
	require.True(t, validUnitName("projects", "Default Project"))
	require.False(t, validUnitName("projects", "project\nforged output"))
	require.False(t, validUnitName("workspaces", "invalid workspace"))
}
