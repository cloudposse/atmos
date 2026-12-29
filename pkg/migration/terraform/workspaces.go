package terraform

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	archiveMethod = "archive"
	workspaceUnit = "workspaces"
	keyLimit      = 1024
)

var (
	ErrTooLarge  = errors.New("source payload exceeds the 16 MiB limit, reduce the source state size before retrying")
	ErrLimited   = errors.New("source rate limited, wait before retrying")
	ErrExclusive = errors.New("exclusive access unconfirmed, inspect active and queued runs, workspace lock owner and migration reason before retrying")
	safeSegment  = regexp.MustCompile(`^[a-zA-Z0-9_][-a-zA-Z0-9_.]*$`)
)

func (s *Selection) filterWorkspaces(i *Inventory) (Filter, error) {
	f := s.Workspaces
	if len(s.Tags)+len(s.Include)+len(s.Exclude) == 0 {
		return f, nil
	}
	if f.All && len(f.IDs) > 0 {
		return Filter{}, ErrSelection
	}
	for _, pattern := range append(slices.Clone(s.Include), s.Exclude...) {
		if _, err := path.Match(pattern, ""); err != nil {
			return Filter{}, ErrSelection
		}
	}
	return s.matchWorkspaceIDs(i, &f)
}

func (s *Selection) matchWorkspaceIDs(i *Inventory, f *Filter) (Filter, error) {
	var ids []string
	for j := range i.Units {
		u := &i.Units[j]
		if u.Kind == workspaceUnit && (len(f.IDs) == 0 || slices.Contains(f.IDs, u.ID)) && s.includes(u) {
			ids = append(ids, u.ID)
		}
	}
	if len(ids) == 0 || len(f.IDs) > 0 && len(ids) != len(f.IDs) {
		return Filter{}, ErrSelection
	}
	return Filter{IDs: ids}, nil
}

func (s *Selection) includes(u *protocol.Unit) bool {
	for _, tag := range s.Tags {
		if !slices.Contains(u.Tags, tag) {
			return false
		}
	}
	matches := func(pattern string) bool { ok, _ := path.Match(pattern, u.Name); return ok }
	return (len(s.Include) == 0 || slices.ContainsFunc(s.Include, matches)) && !slices.ContainsFunc(s.Exclude, matches)
}

func validKey(key string) bool {
	if len(key) > keyLimit {
		return false
	}
	for _, part := range strings.Split(key, "/") {
		if !safeSegment.MatchString(part) {
			return false
		}
	}
	return true
}

func (p *Plan) resolveKey(t *Target) error {
	d := &p.Destination
	t.Workspace = "default"
	if t.Selection.Kind != workspaceUnit {
		t.BackendKey = t.Key
		return nil
	}
	subst := strings.NewReplacer("{workspace}", t.Selection.Name, "{id}", t.Selection.ID, "{organization}", p.Organization)
	if t.Method == archiveMethod {
		prefix := cmp.Or(d.HistoryPrefix, "history")
		t.Key = subst.Replace(prefix) + "/" + t.Selection.ID + "/" + t.State.ID + ".tfstate"
	} else if d.KeyTemplate != "" {
		t.Key = subst.Replace(d.KeyTemplate)
	}
	return d.setPhysicalKey(t, subst)
}

func (d *Destination) setPhysicalKey(t *Target, subst *strings.Replacer) error {
	if d.Backend == localBackend {
		if t.Method == archiveMethod || d.KeyTemplate != "" {
			t.Key = ".atmos/states/" + t.Key
		}
		if !validKey(strings.TrimPrefix(t.Key, ".atmos/states/")) {
			return ErrTarget
		}
	} else if !validKey(t.Key) {
		return ErrTarget
	}
	if d.Backend != localBackend && !d.Final {
		t.Key = "evaluation/" + t.Key
	}
	t.BackendKey = t.Key
	if d.Workspace == "" || t.Method == archiveMethod {
		return nil
	}
	return d.workspaceKey(t, subst)
}

func (d *Destination) workspaceKey(t *Target, subst *strings.Replacer) error {
	if d.Backend != s3Backend {
		return ErrTarget
	}
	t.Workspace = subst.Replace(d.Workspace)
	if !safeSegment.MatchString(t.Workspace) {
		return ErrTarget
	}
	if t.Workspace == "default" {
		return nil
	}
	prefix := cmp.Or(d.WorkspacePrefix, "env:")
	if prefix != "env:" && !validKey(prefix) {
		return ErrTarget
	}
	t.Key = prefix + "/" + t.Workspace + "/" + t.BackendKey
	if len(t.Key) > keyLimit {
		return ErrTarget
	}
	return nil
}

func (p *Plan) reserve(t *Target, owners map[string]bool) error {
	if err := p.resolveKey(t); err != nil {
		return err
	}
	for _, k := range []string{t.Key, t.Key + ".tflock", t.Key + ".metadata.json"} {
		if p.Destination.Backend == s3Backend && len(k) > keyLimit {
			return ErrTarget
		}
		if dLocal := p.Destination.Backend == localBackend; dLocal {
			k = strings.ToLower(k)
		}
		if owners[k] {
			return ErrCollision
		}
		owners[k] = true
	}
	return nil
}

func (p *Plan) assess(ctx context.Context, u *adoption.Selection, fetch Fetch) error {
	if u.Kind == workspaceUnit && u.Revision == "" {
		p.NoState = append(p.NoState, u.ID)
		return nil
	}
	ev, err := fetch(ctx, &adoption.Request{Organization: p.Organization, Selection: *u, History: p.Destination.History && u.Kind == workspaceUnit})
	if err != nil {
		return err
	}
	if err = sourceProblem(ev); err != nil {
		return err
	}
	if err = p.expand(u, ev); err != nil {
		return err
	}
	if u.Kind != workspaceUnit {
		return nil
	}
	return p.archives(ctx, u, ev, fetch)
}

func (p *Plan) archives(ctx context.Context, u *adoption.Selection, ev *adoption.Evidence, fetch Fetch) error {
	active := p.Targets[len(p.Targets)-1]
	active.State = ev.State
	active.Identity = ev.Identity
	p.Targets[len(p.Targets)-1] = active
	if ev.State == nil || ev.State.ID != u.Revision {
		return ErrChanged
	}
	slices.SortFunc(ev.History, func(a, b adoption.StateVersion) int { return cmp.Compare(a.ID, b.ID) })
	for _, old := range ev.History {
		if !p.Destination.History || !safeSegment.MatchString(old.ID) || old.ID == u.Revision {
			return ErrChanged
		}
		got, err := fetch(ctx, &adoption.Request{Organization: p.Organization, Selection: *u, Archive: old.ID})
		if problem := sourceProblem(got); problem != nil {
			return problem
		}
		if err != nil || !validArchive(u, got, &old) {
			return ErrChanged
		}
		t := active
		t.Name += "-archive-" + digest([]byte(old.ID))[:nameLength]
		t.Method = archiveMethod
		t.State = got.State
		t.Identity = got.Identity
		t.Fingerprint = got.Digest
		p.Targets = append(p.Targets, t)
	}
	return nil
}

// MetadataPreview never invokes the source, opens a backend or reads state.
func (i *Inventory) MetadataPreview(s *Selection, d *Destination) (*Plan, error) {
	defer perf.Track(nil, "migration.Inventory.MetadataPreview")()
	if !d.valid() || d.History {
		return nil, ErrTarget
	}
	selected, err := i.Select(s)
	if err != nil {
		return nil, err
	}
	selected, _, err = s.narrow(selected)
	if err != nil {
		return nil, err
	}
	p := &Plan{Source: i.Source, Organization: i.Organization, Endpoint: i.Endpoint, Destination: *d, MetadataOnly: true, Schema: 1}
	for j := range selected {
		u := &selected[j]
		if u.Kind != workspaceUnit {
			return nil, ErrSelection
		}
		if u.Revision == "" {
			p.NoState = append(p.NoState, u.ID)
			continue
		}
		if err = p.addGroups(map[string][]adoption.Object{"": nil}, u, ""); err != nil {
			return nil, err
		}
	}
	return p, p.render()
}

func (t *Target) request(org string, include bool) *adoption.Request {
	req := &adoption.Request{Organization: org, Selection: t.Selection, IncludeSnapshot: include}
	if t.Method == archiveMethod {
		req.Archive = t.State.ID
	}
	return req
}

func (t *Target) metadata() []byte {
	data, _ := json.Marshal(map[string]any{"workspace": t.Selection.ID, "name": t.Selection.Name, "state": t.State, "identity": t.Identity, "sha256": t.Fingerprint, "key": t.Key})
	return data
}

func validArchive(u *adoption.Selection, got *adoption.Evidence, old *adoption.StateVersion) bool {
	return validEvidence(u, got) && got.State != nil && *got.State == *old
}

func sourceProblem(ev *adoption.Evidence) error {
	if ev == nil {
		return ErrChanged
	}
	switch ev.Problem {
	case "payload-too-large":
		return ErrTooLarge
	case "rate-limited":
		return ErrLimited
	case "":
		return nil
	default:
		return ErrChanged
	}
}
