package terraform

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/stretchr/testify/require"
)

func TestCorroborateCurrentState(t *testing.T) {
	payload := []byte(`{"serial":7,"lineage":"source","resources":[{"id":"expected"}]}`)
	for _, tc := range []struct {
		name, readback, identity string
		change, archive          bool
		want                     string
	}{
		{name: "legacy verified", identity: "legacy-md5-only", readback: string(payload), want: corroboratedCurrentState},
		{name: "legacy mismatch", identity: "legacy-md5-only", readback: "{}", want: "legacy-md5-only"},
		{name: "legacy archive", identity: "legacy-md5-only", archive: true, want: "legacy-md5-only"},
		{name: "matching JSON", readback: `{"lineage":"source","serial":7,"resources":[{"id":"expected"}]}`, want: corroboratedCurrentState},
		{name: "swapped snapshot with unchanged serial and lineage", readback: `{"serial":7,"lineage":"source","resources":[{"id":"wrong"}]}`, want: "unverifiable"},
		{name: "changed source after pull", readback: string(payload), change: true},
		{name: "archive is excluded", readback: string(payload), archive: true, want: "unverifiable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			fetch := func(_ context.Context, q *adoption.Request) (*adoption.Evidence, error) {
				calls++
				ev := &adoption.Evidence{Revision: "sv", Digest: digest(payload), Identity: "unverifiable", State: &adoption.StateVersion{ID: "sv", Serial: 7}}
				if tc.identity != "" {
					ev.Identity = tc.identity
				}
				if q.IncludeSnapshot {
					ev.Snapshot = payload
				}
				if calls == 3 && tc.change {
					ev.Revision = "new"
				}
				return ev, nil
			}
			pulls := 0
			check := corroborateCurrentState(fetch, func(context.Context, *adoption.Request) ([]byte, error) { pulls++; return []byte(tc.readback), nil })
			q := &adoption.Request{Selection: adoption.Selection{Kind: "workspaces", Revision: "sv"}, IncludeSnapshot: true}
			if tc.archive {
				q.Archive = "old"
			}
			got, err := check(t.Context(), q)
			if tc.change {
				require.ErrorIs(t, err, ErrChanged)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Identity)
			require.Equal(t, payload, got.Snapshot)
			if tc.archive {
				require.Zero(t, pulls)
			} else {
				require.Equal(t, 1, pulls)
			}
		})
	}
}

func TestLegacyCurrentStatePull(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX fixture executable")
	}
	dir := t.TempDir()
	root := t.TempDir()
	t.Setenv("PATH", dir)
	const state = `{"lineage":"fixture","serial":7,"resources":[]}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform"), []byte("#!/bin/sh\n[ \"$*\" = 'state pull' ] || exit 1\nprintf '%s' '"+state+"'\n"), 0o700))
	q := &adoption.Request{Selection: adoption.Selection{Kind: workspaceUnit, ID: "ws", Revision: "sv"}}
	fetch := func(_ context.Context, request *adoption.Request) (*adoption.Evidence, error) {
		ev := &adoption.Evidence{Identity: "legacy-md5-only", Revision: "sv", State: &adoption.StateVersion{ID: "sv", Serial: 7}, Digest: digest([]byte(state))}
		if request.IncludeSnapshot {
			ev.Snapshot = []byte(state)
		}
		return ev, nil
	}
	check := CorroborateCurrentState(fetch, "synthetic", func() []Original { return []Original{{Unit: "ws", Path: root}} })
	weak, err := check(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, "legacy-md5-only", weak.Identity)
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n cloud {}\n}\n"), 0o600))
	got, err := check(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, corroboratedCurrentState, got.Identity)
	require.Empty(t, got.Snapshot)
	q.Selection.ID = "another"
	weak, err = check(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, "legacy-md5-only", weak.Identity)
}

func TestCurrentStateWriterVersion(t *testing.T) {
	const source = `{"version":4,"terraform_version":"1.9.7","lineage":"source","serial":7,"resources":[{"private":"original","terraform_version":"nested"}],"outputs":{"value":42}}`
	pulled := strings.Replace(source, "1.9.7", "1.9.8", 1)
	require.True(t, sameStateJSON([]byte(source), []byte(pulled), 7))
	for _, pair := range [][2]string{{"original", "changed"}, {"nested", "changed"}, {"42", "43"}, {"source", "other"}, {`"serial":7`, `"serial":8`}, {`"version":4`, `"version":3`}, {`"1.9.8"`, "null"}, {`"terraform_version":"1.9.8",`, ""}} {
		require.False(t, sameStateJSON([]byte(source), []byte(strings.Replace(pulled, pair[0], pair[1], 1)), 7), pair)
	}
}

func TestCurrentStateConnection(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		block string
		want  bool
	}{
		{`backend "remote" {}`, true},
		{`backend "remote" { hostname = "app.terraform.io" }`, true},
		{`backend "remote" { hostname = "other.invalid" }`, false},
		{`backend "remote" { hostname = var.host }`, false},
		{`backend "s3" {}`, false},
		{`cloud {}`, true},
		{`cloud { hostname = "other.invalid" }`, false},
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {\n"+tc.block+"\n}\n"), 0o600))
		require.Equal(t, tc.want, hasHCPCloudBlock(root), tc.block)
	}
}
