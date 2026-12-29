package main

import (
	"context"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

// Inventory identifiers only. Never request variable values or follow links.
func (r *reader) workspaceAccess(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
	s := q.Selection
	if s.Kind != workspaceKind || !validPath.MatchString(s.ID) || q.IncludeSnapshot || q.History || q.Archive != "" || q.Owner != "" || q.Reason != "" {
		return nil, errScope
	}
	a := assessment{token: r.token, client: r.client}
	a.Endpoint = r.endpoint
	access := &adoption.WorkspaceAccess{Workspace: s.ID, Consumers: []string{}, VariableSets: []adoption.VariableSet{}}
	prefix := "/workspaces/" + s.ID + "/"
	access.ConsumersIncomplete = !a.readAssociations(ctx, prefix+"relationships/remote-state-consumers", workspaceKind, func(item *resource) {
		access.Consumers = append(access.Consumers, item.ID)
	})
	access.VariableSetsIncomplete = !a.readAssociations(ctx, prefix+"varsets", "varsets", func(item *resource) {
		access.VariableSets = append(access.VariableSets, adoption.VariableSet{ID: item.ID, Priority: item.Attributes.Priority, Global: item.Attributes.Global})
	})
	return &adoption.Evidence{Revision: s.Revision, Access: access}, ctx.Err()
}

func (a *assessment) readAssociations(ctx context.Context, path, kind string, add func(*resource)) bool {
	seen := map[string]bool{}
	for n := 1; n <= pageLimit; n++ {
		p, problem := a.read(ctx, path, n)
		if problem != "" {
			return false
		}
		for j := range p.Data {
			item := &p.Data[j]
			if item.Type != kind || !validPath.MatchString(item.ID) || seen[item.ID] {
				return false
			}
			seen[item.ID] = true
			add(item)
		}
		pg := p.Meta.Pagination
		if pg.Current != n {
			return false
		}
		if pg.Next == nil {
			return pg.Total == n || n == 1 && pg.Total == 0 && len(p.Data) == 0
		}
		if *pg.Next != n+1 || pg.Total <= n {
			return false
		}
	}
	return false
}
