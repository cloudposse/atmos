package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/backend/statestore"
)

var (
	ErrLocked  = errors.New("another migration holds the project lock")
	ErrVerify  = errors.New("destination readback, import coverage or original configuration plan failed")
	ErrStorage = statestore.ErrStorage
)

// A Store must implement create-if-absent, even if another writer races the read.
type Store = statestore.Store

type Run struct {
	Current    string
	Status     map[string]string
	Progress   func(string, string, string)
	LockSource bool
	Base       string
	Approve    string
	VerifyOnly bool
	Fetch      Fetch
	Store      Store
	engineEnv  []string
}

func (p *Plan) checkFiles(base string, require bool) error {
	for name, want := range p.Files {
		if err := safePath(base, name); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(base, name))
		if errors.Is(err, os.ErrNotExist) && !require {
			continue
		}
		if err != nil || string(data) != want {
			return ErrCollision
		}
	}
	return p.sameConfigurations(base, require)
}

func safePath(base, name string) error {
	if !filepath.IsLocal(name) {
		return ErrCollision
	}
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		base = filepath.Join(base, part)
		st, err := os.Lstat(base)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() && !st.IsDir() {
			return ErrCollision
		}
	}
	return nil
}

func createFile(base, name string, data []byte) error {
	if err := safePath(base, name); err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(name), privateDirectory); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(name), ".pending-"+digest(data))
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFile)
	if err != nil {
		return ErrCollision
	}
	defer func() { _ = root.Remove(tmp) }()
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return ErrStorage
	}
	if err = root.Link(tmp, name); err != nil {
		return ErrCollision
	}
	return nil
}

func (p *Plan) publish(base string) error {
	if err := p.publishOriginals(base); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(p.Files)) {
		content := []byte(p.Files[name])
		if got, err := os.ReadFile(filepath.Join(base, name)); err == nil && bytes.Equal(got, content) {
			continue
		}
		if err := createFile(base, name, content); err != nil {
			return err
		}
	}
	return nil
}

// Execute never runs apply. The reviewed configuration is regenerated on every
// invocation. A receipt identifies bytes prepared before a conditional creation.
func (p *Plan) Execute(ctx context.Context, r *Run) error {
	defer perf.Track(nil, "migration.Plan.Execute")()
	if err := p.authorize(r); err != nil {
		return err
	}
	if !p.approved(r) {
		return ErrChanged
	}
	if slices.ContainsFunc(p.Targets, func(t Target) bool { return t.Method == missingMethod }) {
		return ErrInputs
	}
	if err := safePath(r.Base, ".atmos/migrations/adoption.lock"); err != nil {
		return err
	}
	lock := filelock.New(filepath.Join(r.Base, ".atmos", "migrations", "adoption.lock"))
	release, ok, err := lock.TryExclusive()
	if err != nil || !ok {
		return ErrLocked
	}
	defer release()
	if err = p.checkFiles(r.Base, r.VerifyOnly); err != nil {
		return err
	}
	if err = p.recheck(ctx, r); err != nil {
		return err
	}
	return p.transfer(ctx, r)
}

func (p *Plan) recheck(ctx context.Context, r *Run) error {
	for j := range p.Targets {
		if _, err := p.refresh(ctx, r, &p.Targets[j], false); err != nil {
			r.Current = p.Targets[j].Selection.ID
			return err
		}
	}
	return nil
}

func (p *Plan) transfer(ctx context.Context, r *Run) error {
	var err error
	if err = r.preflight(ctx); err != nil {
		return err
	}
	prepared := map[string][]byte{}
	for n := range p.Targets {
		t := &p.Targets[n]
		r.progress(t, "checking")
		candidate, err := p.prepare(ctx, r, t)
		if err != nil {
			return err
		}
		if candidate != nil {
			prepared[t.Key] = candidate
		} else {
			r.progress(t, "verified")
		}
	}
	if err = p.recheck(ctx, r); err != nil {
		return err
	}
	if err = p.acquireAll(ctx, r); err != nil {
		return err
	}
	if r.VerifyOnly {
		return nil
	}
	return p.install(ctx, r, prepared)
}

func (p *Plan) install(ctx context.Context, r *Run, prepared map[string][]byte) error {
	if err := p.checkFiles(r.Base, false); err != nil {
		return err
	}
	if err := p.publish(r.Base); err != nil {
		return err
	}
	for j := range p.Targets {
		t := &p.Targets[j]
		r.progress(t, "committing")
		if err := p.exclusive(ctx, r, t, false); err != nil {
			return err
		}
		if b := prepared[t.Key]; b != nil {
			if err := p.commit(ctx, r, t, b); err != nil {
				return err
			}
		}
		if err := t.checkMetadata(ctx, r, true); err != nil {
			return err
		}
		r.progress(t, "verified")
	}
	return nil
}

func (p *Plan) receipt(t *Target) string {
	// Adding configuration after a copy must not require replacing state.
	identity := p.Digest
	if t.Method == snapshotMethod {
		b, _ := json.Marshal([]any{p.Destination, t.Key, t.Selection, t.Fingerprint})
		identity = digest(b)
	}
	return filepath.Join(".atmos", "migrations", p.Project, "receipt-"+t.Name+"-"+identity)
}

func (p *Plan) prepare(ctx context.Context, r *Run, t *Target) ([]byte, error) {
	if err := t.checkMetadata(ctx, r, false); err != nil {
		return nil, err
	}
	if err := p.unlocked(ctx, r, t); err != nil {
		return nil, err
	}
	b, err := r.Store.Read(ctx, t.Key)
	if err != nil {
		return nil, err
	}
	if b != nil {
		return nil, p.verifyExisting(ctx, r, t, b)
	}
	return p.candidate(ctx, r, t)
}

func (p *Plan) verifyExisting(ctx context.Context, r *Run, t *Target, b []byte) error {
	if err := safePath(r.Base, p.receipt(t)); err != nil {
		return err
	}
	receipt, err := os.ReadFile(filepath.Join(r.Base, p.receipt(t)))
	if err != nil || string(receipt) != digest(b) || t.Method == snapshotMethod && digest(b) != t.Fingerprint {
		return ErrCollision
	}
	return r.check(ctx, p, t, b)
}

func (p *Plan) candidate(ctx context.Context, r *Run, t *Target) ([]byte, error) {
	if r.VerifyOnly {
		return nil, ErrVerify
	}
	ev, err := p.refresh(ctx, r, t, true)
	if err != nil {
		return nil, err
	}
	if t.Selection.Kind == "workspaces" {
		if len(ev.Snapshot) == 0 || digest(ev.Snapshot) != t.Fingerprint {
			return nil, ErrChanged
		}
		return ev.Snapshot, r.check(ctx, p, t, ev.Snapshot)
	}
	candidate, err := r.importObjects(ctx, p, t)
	if err != nil {
		return nil, err
	}
	return candidate, r.check(ctx, p, t, candidate)
}

func (p *Plan) refresh(ctx context.Context, r *Run, t *Target, include bool) (*adoption.Evidence, error) {
	ev, err := r.Fetch(ctx, t.request(p.Organization, include))
	if err != nil || ev == nil || ev.Digest != t.Fingerprint || ev.Revision != t.Selection.Revision || ev.Identity != t.Identity || !reflect.DeepEqual(ev.State, t.State) {
		return nil, ErrChanged
	}
	return ev, nil
}

func (p *Plan) commit(ctx context.Context, r *Run, t *Target, b []byte) error {
	if _, err := p.refresh(ctx, r, t, false); err != nil {
		return err
	}
	name := p.receipt(t)
	if err := safePath(r.Base, name); err != nil {
		return err
	}
	if err := saveReceipt(r.Base, name, []byte(digest(b))); err != nil {
		return err
	}
	if err := p.unlocked(ctx, r, t); err != nil {
		return err
	}
	if err := p.exclusive(ctx, r, t, false); err != nil {
		return err
	}
	if err := r.Store.Create(ctx, t.Key, b); err != nil {
		return err
	}
	return p.readback(ctx, r, t, b)
}

func (p *Plan) readback(ctx context.Context, r *Run, t *Target, b []byte) error {
	got, err := r.Store.Read(ctx, t.Key)
	if err != nil || !bytes.Equal(got, b) {
		return ErrVerify
	}
	if _, err = p.refresh(ctx, r, t, false); err != nil {
		return err
	}
	if err := p.exclusive(ctx, r, t, false); err != nil {
		return err
	}
	return r.check(ctx, p, t, got)
}

func readBounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, protocol.MaxSize+1))
	if err != nil || len(b) > protocol.MaxSize {
		return nil, ErrStorage
	}
	return b, nil
}

// Replace the intent atomically. A repeated import can produce a fresh lineage
// when an earlier attempt stopped after preparing but before creating state.
func saveReceipt(base, name string, data []byte) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	path := name + ".pending-" + digest(data)
	if err = createFile(base, path, data); err != nil {
		return err
	}
	defer func() { _ = root.Remove(path) }()
	return root.Rename(path, name)
}

func (p *Plan) unlocked(ctx context.Context, r *Run, t *Target) error {
	if p.Destination.Backend != s3Backend {
		return nil
	}
	lock, err := r.Store.Read(ctx, t.Key+".tflock")
	if err != nil {
		return err
	}
	if lock != nil {
		return ErrLocked
	}
	return nil
}

func (r *Run) preflight(ctx context.Context) error {
	if r.Store.Identify != nil {
		if err := r.Store.Identify(ctx); err != nil {
			return err
		}
	}
	if !r.VerifyOnly && r.Store.Provision != nil {
		if err := r.Store.Provision(ctx); err != nil {
			return ErrStorage
		}
	}
	if r.Store.Check != nil {
		return r.Store.Check(ctx)
	}
	return nil
}

func (p *Plan) approved(r *Run) bool {
	return r.Approve != "" && r.Approve == p.Digest && len(p.Targets) > 0
}
