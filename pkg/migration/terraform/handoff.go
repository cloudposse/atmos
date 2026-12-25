package terraform

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	core "github.com/cloudposse/atmos/pkg/migration"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Rehearse uses only disposable engine directories. No destination client or
// source lock is opened. The caller must approve the configuration digest.
func (p *Plan) Rehearse(ctx context.Context, r *Run) error {
	defer perf.Track(nil, "migration.Plan.Rehearse")()
	if p.MetadataOnly || len(p.Targets) == 0 || p.Digest == "" || p.Digest != r.Approve {
		return ErrChanged
	}
	if err := p.checkFiles(r.Base, false); err != nil {
		return err
	}
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Method == missingMethod {
			return ErrInputs
		}
		r.progress(t, "rehearsing")
		if _, err := p.candidate(ctx, r, t); err != nil {
			return err
		}
		r.progress(t, "rehearsed")
	}
	return p.recheck(ctx, r)
}

var ErrIdentity = errors.New("could not verify the source state snapshot")

type ownership struct {
	Reason string `json:"reason"`
	Owner  string `json:"owner,omitempty"`
}

func (p *Plan) authorize(r *Run) error {
	if p.Destination.Backend == azureBackend && !r.VerifyOnly && p.AccountChanges != azureProtection {
		return ErrChanged
	}
	if err := p.CheckSnapshotIdentity(); err != nil {
		return err
	}
	if p.MetadataOnly {
		return ErrChanged
	}
	return p.authorizeFinal(r)
}

// CheckSnapshotIdentity checks that each reviewed snapshot has independent identity evidence.
func (p *Plan) CheckSnapshotIdentity() error {
	defer perf.Track(nil, "terraform.Plan.CheckSnapshotIdentity")()
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.State != nil && t.Identity != "source-sha256" && t.Identity != "serial-and-lineage" && t.Identity != corroboratedCurrentState {
			return ErrIdentity
		}
	}
	return nil
}

func (p *Plan) authorizeFinal(r *Run) error {
	if !p.Destination.Final {
		if r.LockSource {
			return ErrExclusive
		}
		return nil
	}
	if p.Destination.Backend != s3Backend || !r.VerifyOnly && !r.LockSource {
		return ErrExclusive
	}
	for j := range p.Targets {
		if p.Targets[j].Selection.Kind != "workspaces" {
			return ErrExclusive
		}
	}
	return nil
}

func (p *Plan) lockPath(t *Target) string {
	// A failed-only retry changes the batch digest. Bind ownership to the
	// reviewed workspace and destination, shared by active and archive reads.
	scope, _ := json.Marshal([]any{p.Source, p.Endpoint, p.Organization, t.Selection.ID, t.Selection.Revision, p.Destination})
	return filepath.Join(".atmos", "migrations", p.Project, "lock-"+digest(scope)+".json")
}

func (p *Plan) ownership(r *Run, t *Target, acquire bool) (ownership, error) {
	var record ownership
	name := p.lockPath(t)
	if safePath(r.Base, name) != nil {
		return record, ErrCollision
	}
	b, err := os.ReadFile(filepath.Join(r.Base, name))
	if errors.Is(err, os.ErrNotExist) && acquire {
		record.Reason = "atmos-" + rand.Text()
		data, _ := json.Marshal(record)
		return record, createFile(r.Base, name, data)
	}
	if err != nil || core.Decode(b, &record) != nil || !core.ValidID(record.Reason) {
		return record, ErrExclusive
	}
	return record, nil
}

func (p *Plan) exclusive(ctx context.Context, r *Run, t *Target, acquire bool) error {
	if !p.Destination.Final {
		return nil
	}
	record, err := p.ownership(r, t, acquire)
	if err != nil {
		return err
	}
	q := &adoption.Request{Organization: p.Organization, Selection: t.Selection, Reason: record.Reason, Owner: record.Owner, Action: "check"}
	if record.Owner == "" {
		if !acquire {
			return ErrExclusive
		}
		q.Action = "lock"
	}
	ev, err := r.Fetch(ctx, q)
	if err != nil || !validOwner(ev, t) {
		return ErrExclusive
	}
	if record.Owner != "" && record.Owner != ev.Owner {
		return ErrExclusive
	}
	if record.Owner == "" {
		record.Owner = ev.Owner
		data, _ := json.Marshal(record)
		return saveReceipt(r.Base, p.lockPath(t), data)
	}
	return nil
}

func (p *Plan) acquireAll(ctx context.Context, r *Run) error {
	if !p.Destination.Final {
		return nil
	}
	for j := range p.Targets {
		t := &p.Targets[j]
		if t.Method == archiveMethod {
			continue
		}
		r.Current, r.CurrentKey = t.Selection.ID, t.Key
		if err := p.exclusive(ctx, r, t, !r.VerifyOnly); err != nil {
			return err
		}
	}
	return p.recheck(ctx, r)
}

func (t *Target) checkMetadata(ctx context.Context, r *Run, create bool) error {
	if t.State == nil {
		return nil
	}
	key := t.Key + ".metadata.json"
	b, err := r.Store.Read(ctx, key)
	if err != nil {
		return err
	}
	if metadataOptional(b, create, r) {
		return nil
	}
	if b == nil && create {
		if err = r.Store.Create(ctx, key, t.metadata()); err != nil {
			return err
		}
		b, err = r.Store.Read(ctx, key)
	}
	if err != nil || !bytes.Equal(b, t.metadata()) {
		return ErrCollision
	}
	return nil
}

func validOwner(ev *adoption.Evidence, t *Target) bool {
	return ev != nil && ev.Problem == "" && core.ValidID(ev.Owner) && ev.Revision == t.Selection.Revision
}

func metadataOptional(b []byte, create bool, r *Run) bool {
	return b == nil && !create && !r.VerifyOnly
}
