package terraform

import (
	"context"
	"testing"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/stretchr/testify/require"
)

func TestCorroborateCurrentState(t *testing.T) {
	payload := []byte(`{"serial":7,"lineage":"source","resources":[{"id":"expected"}]}`)
	for _, tc := range []struct {
		name, readback  string
		change, archive bool
		want            string
	}{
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
