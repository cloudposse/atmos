package migration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/schema"
)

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

func TestProjectAndStateCollisions(t *testing.T) {
	base := t.TempDir()
	d := Destination{Backend: "local", Engine: "terraform"}
	require.NoError(t, d.CheckExisting(base))
	require.NoError(t, createFile(base, "atmos.yml", nil))
	require.ErrorIs(t, d.CheckExisting(base), ErrCollision)
	require.NoError(t, os.Remove(filepath.Join(base, "atmos.yml")))
	require.NoError(t, createFile(base, "atmos.yaml", []byte("[")))
	require.ErrorIs(t, d.CheckExisting(base), ErrTarget)
	require.NoError(t, os.WriteFile(filepath.Join(base, "atmos.yaml"), []byte(scaffold), privateFile))
	require.NoError(t, d.CheckExisting(base))
	require.NoError(t, createFile(base, "stacks/demo.yml", []byte("components: {terraform: {app: {backend_type: s3}, other: {}}}")))
	require.ErrorIs(t, d.CheckExisting(base), ErrChanged)
	require.NoError(t, createFile(base, "stacks/broken.yaml", []byte("[")))
	require.ErrorIs(t, d.CheckExisting(base), ErrTarget)
	_, err := ExistingDestination(filepath.Join(base, "stacks"))
	require.NoError(t, err)
	require.Error(t, scanStacks(filepath.Join(base, "missing"), &d))
	store, err := d.OpenStore(t.Context(), base, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	_, err = store.Read(t.Context(), "../escape")
	require.ErrorIs(t, err, ErrCollision)
	require.ErrorIs(t, store.Create(t.Context(), "../escape", nil), ErrCollision)
	require.Error(t, createFile(filepath.Join(base, "missing"), "file", nil))
	require.Error(t, createFile(base, "atmos.yaml/sub", nil))
	require.NoError(t, os.WriteFile(filepath.Join(base, ".pending-"+digest(nil)), nil, privateFile))
	require.ErrorIs(t, createFile(base, "pending", nil), ErrCollision)
	p := Plan{Files: map[string]string{"../outside": "no"}}
	require.Error(t, p.publish(base))
	require.Error(t, p.checkFiles(base, true))
	p.Files = map[string]string{"atmos.yaml": "different"}
	require.ErrorIs(t, p.checkFiles(base, true), ErrCollision)
}

func TestReviewedConfigurationBoundaries(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join("components", "terraform", "app")
	_, _, err := configuration(base, "app")
	require.Error(t, err)
	require.NoError(t, createFile(base, filepath.Join(dir, ".git", "metadata"), nil))
	_, _, err = configuration(base, "app")
	require.Error(t, err)
	require.NoError(t, createFile(base, filepath.Join(dir, "main.tf"), []byte("terraform {}")))
	require.NoError(t, createFile(base, filepath.Join(dir, "backend.tf.json"), nil))
	files, _, err := configuration(base, "app")
	require.NoError(t, err)
	require.Len(t, files, 1)
	p := Plan{Targets: []Target{{Directory: "app"}}}
	require.ErrorIs(t, p.sameConfigurations(base, true), ErrChanged)
	require.NoError(t, createFile(base, filepath.Join(dir, "state.tfstate"), nil))
	_, _, err = configuration(base, "app")
	require.Error(t, err)
	for _, path := range []string{"relative", filepath.Join(base, "missing"), filepath.Join(base, dir, "main.tf")} {
		_, err = stageOriginal(path)
		require.Error(t, err)
	}
	require.ErrorIs(t, p.BindOriginals(base, []Original{{Unit: "wrong", Directory: "app", Path: base}}), ErrInputs)
	require.NoError(t, createFile(base, "inputs.json", []byte("[]")))
	_, err = ReadInputs(filepath.Join(base, "inputs.json"))
	require.ErrorIs(t, err, ErrInputs)
}

func TestInvalidReviewInputs(t *testing.T) {
	inv := Inventory{Report: protocol.Report{Units: []protocol.Unit{{Kind: "workspaces", ID: "ws", Name: "app", Revision: "sv"}}}}
	sel := Selection{Workspaces: Filter{All: true}}
	for _, d := range []Destination{{}, {Engine: "tofu", Backend: "unknown"}, {Engine: "terraform", Backend: "azurerm"}} {
		_, err := d.OpenStore(t.Context(), t.TempDir(), &schema.AtmosConfiguration{})
		require.ErrorIs(t, err, ErrTarget)
		_, err = inv.Preview(t.Context(), "demo", &sel, &d, nil)
		require.ErrorIs(t, err, ErrTarget)
		_, err = inv.MetadataPreview(&sel, &d)
		require.ErrorIs(t, err, ErrTarget)
	}
	d := Destination{Engine: "tofu", Backend: "local"}
	for _, s := range []Selection{{}, {Include: []string{"["}}, {Workspaces: Filter{All: true, IDs: []string{"ws"}}, Tags: []string{"dev"}}, {Workspaces: Filter{All: true}, Retry: []string{"unknown"}}} {
		_, err := inv.MetadataPreview(&s, &d)
		require.Error(t, err)
		_, err = inv.Preview(t.Context(), "demo", &s, &d, nil)
		require.Error(t, err)
	}
	d.Workspace = "default"
	subst := strings.NewReplacer("{workspace}", "app")
	require.Error(t, d.workspaceKey(&Target{}, subst))
	d.Backend = "s3"
	require.NoError(t, d.workspaceKey(&Target{}, subst))
	d.Workspace = "../unsafe"
	require.Error(t, d.workspaceKey(&Target{}, subst))
	d.Workspace = "app"
	d.WorkspacePrefix = "../outside"
	require.Error(t, d.workspaceKey(&Target{}, subst))
	d.WorkspacePrefix = "env:"
	require.Error(t, d.workspaceKey(&Target{BackendKey: strings.Repeat("a", keyLimit)}, subst))
}

func TestArchiveEvidenceBoundaries(t *testing.T) {
	u := protocol.Selection{Revision: "sv"}
	p := Plan{Targets: []Target{{}}}
	ev := protocol.Evidence{}
	require.ErrorIs(t, p.archives(t.Context(), &u, &ev, nil), ErrChanged)
	ev.State = &protocol.StateVersion{ID: "sv"}
	ev.History = []protocol.StateVersion{{ID: "old"}, {ID: "older"}}
	require.ErrorIs(t, p.archives(t.Context(), &u, &ev, nil), ErrChanged)
	p.Destination.History = true
	for _, problem := range []string{"rate-limited", "unknown", ""} {
		fetch := func(context.Context, *protocol.Request) (*protocol.Evidence, error) {
			return &protocol.Evidence{Problem: problem}, nil
		}
		err := p.archives(t.Context(), &u, &ev, fetch)
		if problem == "rate-limited" {
			require.ErrorIs(t, err, ErrLimited)
		} else {
			require.ErrorIs(t, err, ErrChanged)
		}
	}
}

func TestRefuseUnreviewedHandoff(t *testing.T) {
	ctx := t.Context()
	r := &Run{Base: t.TempDir(), Approve: "approved"}
	p := Plan{MetadataOnly: true, Digest: r.Approve, Targets: []Target{{Method: missingMethod}}}
	require.ErrorIs(t, p.Rehearse(ctx, r), ErrChanged)
	require.ErrorIs(t, p.authorize(r), ErrChanged)
	p.MetadataOnly = false
	require.ErrorIs(t, p.Rehearse(ctx, r), ErrInputs)
	p.Files = map[string]string{"../outside": "unsafe"}
	require.ErrorIs(t, p.Rehearse(ctx, r), ErrCollision)
	r.LockSource = true
	require.ErrorIs(t, p.authorize(r), ErrExclusive)
	p.Destination = Destination{Backend: "s3", Final: true}
	require.ErrorIs(t, p.authorize(r), ErrExclusive)
	target := &p.Targets[0]
	target.Selection = protocol.Selection{Kind: "workspaces", ID: "ws", Revision: "sv"}
	require.ErrorIs(t, p.exclusive(ctx, r, target, false), ErrExclusive)
	r.Fetch = func(context.Context, *protocol.Request) (*protocol.Evidence, error) { return nil, ErrLimited }
	require.ErrorIs(t, p.exclusive(ctx, r, target, true), ErrExclusive)
	require.ErrorIs(t, p.exclusive(ctx, r, target, false), ErrExclusive)
	p.Project = "../../../../outside"
	require.ErrorIs(t, p.exclusive(ctx, r, target, true), ErrCollision)
}

func TestPartialOriginalCopy(t *testing.T) {
	src, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	base := t.TempDir()
	p := Plan{Targets: []Target{{Directory: "app", Selection: protocol.Selection{ID: "ws"}}}}
	inputs := []Original{{Directory: "app", Unit: "ws", Path: src}}
	require.Error(t, p.BindOriginals(base, inputs))
	require.NoError(t, createFile(src, "main.tf", []byte("terraform {")))
	require.Error(t, p.BindOriginals(base, inputs))
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte("terraform {}"), privateFile))
	require.NoError(t, p.BindOriginals(base, inputs))
	require.ErrorIs(t, p.checkFiles(base, true), ErrCollision)
	require.NoError(t, p.publish(base))
	require.NoError(t, p.publish(base))
	dest := filepath.Join(base, "components", "terraform", "app")
	require.NoError(t, os.Remove(filepath.Join(dest, "main.tf")))
	require.ErrorIs(t, p.checkFiles(base, true), ErrCollision)
	require.NoError(t, createFile(dest, "main.tf", []byte("different")))
	require.ErrorIs(t, p.checkFiles(base, true), ErrCollision)
	require.ErrorIs(t, p.publish(base), ErrCollision)
	require.NoError(t, os.Remove(filepath.Join(dest, "main.tf")))
	require.NoError(t, createFile(dest, "other.tf", nil))
	require.ErrorIs(t, p.publish(base), ErrCollision)
}

func TestMigrationSymlinkGuards(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(base, ".atmos")))
	_, err := LoadSession(base)
	require.ErrorIs(t, err, ErrCollision)
	require.ErrorIs(t, (&Session{}).Save(base), ErrCollision)
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(base, "stacks")))
	_, err = ExistingDestination(base)
	require.ErrorIs(t, err, ErrCollision)
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(base, "components")))
	_, _, err = configuration(base, "app")
	require.ErrorIs(t, err, ErrCollision)
	p := Plan{Targets: []Target{{Directory: "app"}}}
	require.ErrorIs(t, p.BindProject(base), ErrCollision)
	_, err = storage(base, "../bad", false)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestStorageAndEngineRejections(t *testing.T) {
	base := t.TempDir()
	ctx := t.Context()
	p := Plan{Destination: Destination{Engine: "missing-engine"}}
	r := Run{}
	require.ErrorIs(t, r.isolated(ctx, &p, &Target{}, nil), ErrTarget)
	d := Destination{Backend: "azurerm", Engine: "tofu", Account: "store", Container: "demo", Subscription: "test", ResourceGroup: "group"}
	require.True(t, d.valid())
	require.Equal(t, "store", d.settings("key")["storage_account_name"])
	require.ErrorIs(t, (&Destination{Backend: "local", KeyTemplate: "../key"}).setPhysicalKey(&Target{Key: "../key"}, nil), ErrTarget)
	require.NoError(t, createFile(base, ".atmos", nil))
	_, err := storage(base, "demo", true)
	require.Error(t, err)
	require.NoError(t, createFile(base, "inputs", []byte("invalid")))
	_, err = ReadInputs(filepath.Join(base, "inputs"))
	require.Error(t, err)
}
