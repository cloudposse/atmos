package terraform

import (
	"context"
	"errors"
	"slices"

	"golang.org/x/sync/errgroup"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

const maxParallel = 4

// A retry can narrow an existing selection but never extend it.
func (s *Selection) narrow(items []adoption.Selection) ([]adoption.Selection, []Mapping, error) {
	if len(s.Retry) == 0 {
		return items, s.Inputs, nil
	}
	var selected []adoption.Selection
	for _, u := range items {
		if slices.Contains(s.Retry, u.ID) {
			selected = append(selected, u)
		}
	}
	if len(selected) != len(s.Retry) {
		return nil, nil, ErrSelection
	}
	var inputs []Mapping
	for _, m := range s.Inputs {
		if slices.Contains(s.Retry, m.Unit) {
			inputs = append(inputs, m)
		}
	}
	return selected, inputs, nil
}

// Limit concurrent source reads. Preserve inventory order independently of
// completion order and reject the entire write set on a partial assessment.
func (p *Plan) batch(ctx context.Context, items []adoption.Selection, parallel int, fetch Fetch) error {
	if parallel < 0 || parallel > maxParallel {
		return ErrSelection
	}
	var jobs errgroup.Group
	jobs.SetLimit(max(1, parallel))
	parts := make([]Plan, len(items))
	failures := make([]error, len(items))
	for j := range items {
		jobs.Go(func() error {
			part := &parts[j]
			part.Organization, part.Source, part.Endpoint, part.Destination = p.Organization, p.Source, p.Endpoint, p.Destination
			failures[j] = part.assess(ctx, &items[j], fetch)
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return err
	}
	for j := range items {
		if failures[j] != nil {
			p.Failed = append(p.Failed, items[j].ID)
			continue
		}
		p.NoState = append(p.NoState, parts[j].NoState...)
		p.Targets = append(p.Targets, parts[j].Targets...)
	}
	return errors.Join(failures...)
}

func (r *Run) progress(t *Target, stage string) {
	r.Current = t.Selection.ID
	if r.Progress != nil {
		r.Progress(t.Selection.ID, t.Key, stage)
	}
}
