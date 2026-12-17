package migration

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
)

func TestCurrentAndSelectionBoundaries(t *testing.T) {
	yes, no := true, false
	i := Inventory{Report: protocol.Report{Units: []protocol.Unit{
		{Kind: "stacks", ID: "a"},
		{Kind: "stacks", ID: "b"},
		{Kind: "workspaces", ID: "ws", Revision: "sv"},
		{Kind: "stack-deployments", ID: "d", Parent: "a", Name: "dev"},
		{Kind: "stack-deployments", ID: "other", Parent: "b", Name: "dev"},
		{Kind: "stack-states", ID: "old", Parent: "a", Name: "dev", Current: &no, Status: "completed", Revision: "1"},
		{Kind: "stack-states", ID: "current", Parent: "a", Name: "dev", Current: &yes, Status: "completed", Revision: "1"},
	}}}
	scope := Selection{Stacks: Filter{IDs: []string{"a"}}, Deployments: Filter{All: true}}
	for range 2 {
		result, err := i.Select(&scope)
		require.NoError(t, err)
		require.Len(t, result, 1)
		require.Equal(t, "current", result[0].Revision)
		slices.Reverse(i.Units)
	}
	for _, bad := range []Selection{{}, {Deployments: Filter{IDs: []string{"d"}}}, {Deployments: Filter{All: true}}, {Stacks: scope.Stacks}, {Stacks: scope.Stacks, Deployments: Filter{IDs: []string{"other"}}}, {Workspaces: Filter{IDs: []string{"ws", "ws"}}}, {Workspaces: Filter{IDs: []string{"unknown"}}}, {Stacks: Filter{All: true}, Deployments: Filter{All: true}}} {
		_, err := i.Select(&bad)
		require.ErrorIs(t, err, ErrSelection)
	}
	result, err := i.Select(&Selection{Workspaces: Filter{All: true}})
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, "ws", result[0].ID)
	i.Units[5].Current = &yes
	_, err = i.Select(&scope)
	require.ErrorIs(t, err, ErrSelection)
	i.Units[5].Current = nil
	_, err = i.Select(&scope)
	require.ErrorIs(t, err, ErrSelection)
	i.Units[5].Current = &no
	i.Units[6].Status = "pending"
	_, err = i.Select(&scope)
	require.ErrorIs(t, err, ErrSelection)
}
