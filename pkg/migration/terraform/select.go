package terraform

import (
	"errors"
	"slices"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

var ErrSelection = errors.New("select unique visible IDs with an unambiguous completed current version")

type Filter struct {
	IDs []string
	All bool
}
type Selection struct {
	Parallel                        int
	Retry                           []string
	Tags, Include, Exclude          []string
	Workspaces, Stacks, Deployments Filter
	Inputs                          []Mapping
}

// Select restricts deployments to the selected Stacks. A Stack alone never
// authorizes its children. Workspace selection is independent.
func (i *Inventory) Select(s *Selection) ([]adoption.Selection, error) {
	defer perf.Track(nil, "migration.Inventory.Select")()
	stacks, err := i.matches("stacks", s.Stacks, nil)
	if err != nil {
		return nil, err
	}
	deployments, err := i.matches("stack-deployments", s.Deployments, stacks)
	if err != nil || len(stacks) > 0 && len(deployments) == 0 {
		return nil, ErrSelection
	}
	f, err := s.filterWorkspaces(i)
	if err != nil {
		return nil, err
	}
	workspaces, err := i.matches("workspaces", f, nil)
	if err != nil || len(workspaces)+len(deployments) == 0 {
		return nil, ErrSelection
	}
	return i.resolve(map[string]map[string]bool{"workspaces": workspaces, "stack-deployments": deployments})
}

func (i *Inventory) resolve(selected map[string]map[string]bool) ([]adoption.Selection, error) {
	var out []adoption.Selection
	for idx := range i.Units {
		u := &i.Units[idx]
		if !selected[u.Kind][u.ID] {
			continue
		}
		rev, err := i.revision(u)
		if err != nil {
			return nil, err
		}
		out = append(out, adoption.Selection{Kind: u.Kind, ID: u.ID, Name: u.Name, Parent: u.Parent, Revision: rev})
	}
	return out, nil
}

func (i *Inventory) matches(kind string, f Filter, parents map[string]bool) (map[string]bool, error) {
	result := map[string]bool{}
	if f.All && len(f.IDs) > 0 {
		return nil, ErrSelection
	}
	for idx := range i.Units {
		u := &i.Units[idx]
		if u.Kind != kind || parents != nil && !parents[u.Parent] {
			continue
		}
		if f.All || slices.Contains(f.IDs, u.ID) {
			result[u.ID] = true
		}
	}
	if !f.accepts(len(result)) {
		return nil, ErrSelection
	}
	return result, nil
}

func (f Filter) accepts(n int) bool {
	if f.All {
		return n > 0
	}
	return n == len(f.IDs)
}

func (i *Inventory) revision(u *protocol.Unit) (string, error) {
	if u.Kind == "workspaces" && (u.Revision != "" || u.NoState) {
		return u.Revision, nil
	}
	if u.Kind != "stack-deployments" {
		return "", ErrSelection
	}
	return i.current(u)
}

func (i *Inventory) current(u *protocol.Unit) (string, error) {
	var rev string
	for idx := range i.Units {
		state := &i.Units[idx]
		if state.Kind != "stack-states" || state.Parent != u.Parent || state.Name != u.Name {
			continue
		}
		if state.Current == nil {
			return "", ErrSelection
		}
		if !*state.Current {
			continue
		}
		if rev != "" || state.Status != "completed" {
			return "", ErrSelection
		}
		rev = state.ID
	}
	if rev == "" {
		return "", ErrSelection
	}
	return rev, nil
}
