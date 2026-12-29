package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/schema"
)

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
	require.NoError(t, createFile(base, "pending", nil))
	require.ErrorIs(t, createFile(base, "pending", nil), ErrCollision)
	require.NoError(t, os.WriteFile(filepath.Join(base, "receipt.pending-"+digest(nil)), nil, privateFile))
	require.NoError(t, saveReceipt(base, "receipt", nil))
	require.FileExists(t, filepath.Join(base, "receipt.pending-"+digest(nil)))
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
		_, err = stageOriginal(path, false)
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
	u := adoption.Selection{Revision: "sv"}
	p := Plan{Targets: []Target{{}}}
	ev := adoption.Evidence{}
	require.ErrorIs(t, p.archives(t.Context(), &u, &ev, nil), ErrChanged)
	ev.State = &adoption.StateVersion{ID: "sv"}
	ev.History = []adoption.StateVersion{{ID: "old"}, {ID: "older"}}
	require.ErrorIs(t, p.archives(t.Context(), &u, &ev, nil), ErrChanged)
	p.Destination.History = true
	for _, problem := range []string{"rate-limited", "unknown", ""} {
		fetch := func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
			return &adoption.Evidence{Problem: problem}, nil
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
	target.Selection = adoption.Selection{Kind: "workspaces", ID: "ws", Revision: "sv"}
	require.ErrorIs(t, p.exclusive(ctx, r, target, false), ErrExclusive)
	r.Fetch = func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return nil, ErrLimited }
	require.ErrorIs(t, p.exclusive(ctx, r, target, true), ErrExclusive)
	require.ErrorIs(t, p.exclusive(ctx, r, target, false), ErrExclusive)
	p.Project = "../../../../outside"
	require.ErrorIs(t, p.exclusive(ctx, r, target, true), ErrCollision)
}

func TestPartialOriginalCopy(t *testing.T) {
	src, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	base := t.TempDir()
	p := Plan{Targets: []Target{{Directory: "app", Selection: adoption.Selection{ID: "ws"}}}}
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
	require.NoError(t, createFile(base, "inputs", []byte("invalid")))
	_, err := ReadInputs(filepath.Join(base, "inputs"))
	require.Error(t, err)
}

func TestRecheckExistingState(t *testing.T) {
	p := Plan{Destination: Destination{Backend: s3Backend}, Targets: []Target{{Key: "first", Selection: adoption.Selection{ID: "unit"}}, {Key: "second"}}}
	objects := map[string][]byte{"first": []byte("original"), "second": []byte("other")}
	r := Run{checked: map[string]string{"first": digest(objects["first"]), "second": digest(objects["second"])}, Store: Store{Read: func(_ context.Context, k string) ([]byte, error) { return objects[k], nil }}}
	require.NoError(t, p.confirmDestinations(t.Context(), &r))
	objects["first"] = []byte("updated")
	require.ErrorIs(t, p.confirmDestinations(t.Context(), &r), ErrVerify)
	require.Equal(t, "first", r.CurrentKey)
	objects["first.tflock"] = []byte("locked")
	require.ErrorIs(t, p.confirmDestinations(t.Context(), &r), ErrLocked)
	delete(objects, "first.tflock")
	objects["first"] = []byte("original")
	p.Targets[0].State = &adoption.StateVersion{ID: "sv-1"}
	require.ErrorIs(t, p.confirmDestinations(t.Context(), &r), ErrCollision)
	objects["first.metadata.json"] = p.Targets[0].metadata()
	require.NoError(t, p.confirmDestinations(t.Context(), &r))
}

func TestScopedEngineEnvironment(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "fixture")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "synthetic")
	t.Setenv("AWS_SESSION_TOKEN", "session")
	t.Setenv("TF_TOKEN_app_terraform_io", "excluded")
	t.Setenv("TF_CLI_ARGS", "excluded")
	d := Destination{Backend: s3Backend, Region: "region"}
	require.Equal(t, []string{"AWS_ACCESS_KEY_ID=fixture", "AWS_SECRET_ACCESS_KEY=synthetic", "AWS_REGION=region", "AWS_SESSION_TOKEN=session"}, d.providerEnv())
	d.Profile = "other"
	require.Empty(t, d.providerEnv())
	d.Profile = ""
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	require.Empty(t, d.providerEnv())
	d.Backend = localBackend
	require.Empty(t, d.providerEnv())
	d.Backend = azureBackend
	d.Subscription = "sub"
	t.Setenv("AZURE_CLIENT_ID", "client")
	t.Setenv("AZURE_CLIENT_SECRET", "synthetic")
	t.Setenv("AZURE_TENANT_ID", "tenant")
	require.Equal(t, []string{"ARM_TENANT_ID=tenant", "ARM_CLIENT_ID=client", "ARM_CLIENT_SECRET=synthetic", "ARM_SUBSCRIPTION_ID=sub"}, d.providerEnv())
}

func TestEngineWorkspaceAndLogin(t *testing.T) {
	dir := t.TempDir()
	e := engine{dir: dir}
	require.NoError(t, e.selectWorkspace("default"))
	require.Equal(t, "terraform.tfstate", e.state)
	require.Empty(t, e.env)
	require.ErrorIs(t, e.selectWorkspace("../escape"), ErrTarget)
	require.NoError(t, e.selectWorkspace("prod"))
	require.Equal(t, []string{"TF_WORKSPACE=prod"}, e.env)
	require.Equal(t, filepath.Join("terraform.tfstate.d", "prod", "terraform.tfstate"), e.state)
	require.DirExists(t, filepath.Dir(filepath.Join(dir, e.state)))
	path, err := loginDirectory("windows", dir)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "terraform.d"), path)
	_, err = loginDirectory("windows", "")
	require.Error(t, err)
}

func TestAzureProtectionApproval(t *testing.T) {
	d := Destination{Backend: azureBackend, Engine: "tofu", Account: "store", Container: "demo", ResourceGroup: "group", Subscription: "sub"}
	p, err := workspaceInventory().MetadataPreview(&Selection{Workspaces: Filter{All: true}}, &d)
	require.NoError(t, err)
	require.Contains(t, p.AccountChanges, "entire storage account")
	require.Contains(t, p.AccountChanges, "30 days")
	p.MetadataOnly = false
	require.NoError(t, p.authorize(&Run{}))
	p.AccountChanges = ""
	require.ErrorIs(t, p.authorize(&Run{}), ErrChanged)
}

func TestRetainedOwnershipReadback(t *testing.T) {
	ctx := t.Context()
	selection := adoption.Selection{ID: "ws", Revision: "sv", Kind: workspaceUnit}
	p := Plan{Project: "fixture", Destination: Destination{Backend: s3Backend, Final: true}, Targets: []Target{
		{Selection: selection, Key: "active"}, {Selection: selection, Key: "archive", Method: archiveMethod, State: &adoption.StateVersion{ID: "old"}},
	}}
	var locks, checks int
	owner := "operator"
	r := Run{Base: t.TempDir(), LockSource: true, Fetch: func(_ context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		ev := &adoption.Evidence{Revision: "sv"}
		switch q.Action {
		case "lock":
			locks++
			require.Empty(t, q.Owner)
			ev.Owner = owner
		case "check":
			checks++
			require.Equal(t, "operator", q.Owner)
			ev.Owner = owner
		default:
			if q.Archive != "" {
				ev.State = &adoption.StateVersion{ID: q.Archive}
			}
		}
		return ev, nil
	}}
	require.NoError(t, p.authorizeFinal(&r))
	require.NoError(t, p.acquireAll(ctx, &r))
	r.VerifyOnly = true
	require.NoError(t, p.acquireAll(ctx, &r))
	require.Equal(t, 1, locks)
	require.Equal(t, 1, checks)
	owner = "other"
	require.ErrorIs(t, p.acquireAll(ctx, &r), ErrExclusive)
	r.VerifyOnly = false
	r.LockSource = false
	require.ErrorIs(t, p.authorizeFinal(&r), ErrExclusive)
}

func TestDestinationPreflightFailures(t *testing.T) {
	ctx := t.Context()
	r := Run{Base: t.TempDir(), Approve: "reviewed"}
	p := Plan{Digest: r.Approve, Targets: []Target{{Selection: adoption.Selection{ID: "unit", Kind: workspaceUnit}, Key: "key", Method: snapshotMethod}}}
	target := &p.Targets[0]
	require.NoError(t, os.MkdirAll(filepath.Join(r.Base, ".atmos", "migrations"), privateDirectory))
	r.Store = localStore(r.Base)
	r.Fetch = func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
		return &adoption.Evidence{Revision: "changed"}, nil
	}
	require.ErrorIs(t, p.Execute(ctx, &r), ErrChanged)
	require.Equal(t, "key", r.CurrentKey)
	require.ErrorIs(t, p.commit(ctx, &r, target, nil), ErrChanged)
	require.ErrorIs(t, p.Rehearse(ctx, &r), ErrChanged)
	r.Fetch = func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return &adoption.Evidence{}, nil }
	fail := func(context.Context) error { return ErrLocked }
	r.Store.Identify = fail
	require.ErrorIs(t, p.Execute(ctx, &r), ErrLocked)
	r.Store.Identify = nil
	r.Store.Provision = fail
	require.ErrorIs(t, p.Execute(ctx, &r), ErrStorage)
	r.VerifyOnly = true
	r.Store.Check = fail
	require.ErrorIs(t, p.Execute(ctx, &r), ErrLocked)
	r.Store.Check = nil
	require.ErrorIs(t, p.Execute(ctx, &r), ErrVerify)
	r.VerifyOnly = false
	r.Store.Provision = nil
	require.ErrorIs(t, p.Execute(ctx, &r), ErrChanged)
	target.Method = missingMethod
	require.ErrorIs(t, p.Execute(ctx, &r), ErrInputs)
	r.Approve = ""
	require.ErrorIs(t, p.Execute(ctx, &r), ErrChanged)
}

func TestConditionalWriteFailures(t *testing.T) {
	ctx := t.Context()
	p := Plan{Project: "fixture", Destination: Destination{Backend: s3Backend, Profile: "user", Region: "region", KMS: "key"}}
	require.Equal(t, "key", p.Destination.settings("state")["kms_key_id"])
	require.Equal(t, "user", p.Destination.settings("state")["profile"])
	target := Target{Key: "state", Name: "target", Selection: adoption.Selection{Kind: workspaceUnit, ID: "ws"}}
	r := Run{Base: t.TempDir(), Fetch: func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return &adoption.Evidence{}, nil }}
	r.Store.Read = func(context.Context, string) ([]byte, error) { return nil, ErrStorage }
	_, err := p.prepare(ctx, &r, &target)
	require.ErrorIs(t, err, ErrStorage)
	require.ErrorIs(t, p.commit(ctx, &r, &target, nil), ErrStorage)
	target.State = &adoption.StateVersion{ID: "sv"}
	_, err = p.prepare(ctx, &r, &target)
	require.ErrorIs(t, err, ErrStorage)
	r.Store.Read = func(context.Context, string) ([]byte, error) { return nil, nil }
	r.Store.Create = func(context.Context, string, []byte) error { return ErrCollision }
	require.ErrorIs(t, target.checkMetadata(ctx, &r, true), ErrCollision)
	r.VerifyOnly = true
	require.ErrorIs(t, target.checkMetadata(ctx, &r, false), ErrCollision)
	target.State = nil
	require.ErrorIs(t, p.commit(ctx, &r, &target, nil), ErrCollision)
	p.Destination.Backend = localBackend
	r.Store.Read = func(context.Context, string) ([]byte, error) { return nil, ErrStorage }
	_, err = p.prepare(ctx, &r, &target)
	require.ErrorIs(t, err, ErrStorage)
	require.Error(t, saveReceipt(filepath.Join(r.Base, "missing"), "receipt", nil))
	require.ErrorIs(t, saveReceipt(r.Base, "../escape", nil), ErrCollision)
}

func TestImportGroupValidation(t *testing.T) {
	s := adoption.Selection{ID: "unit", Kind: "stack-deployments", Revision: "rev"}
	ev := adoption.Evidence{Revision: "rev", Digest: strings.Repeat("a", 64), Objects: []adoption.Object{{Component: "app", Address: "a.b"}, {Component: "app", Address: "a.b"}}}
	p := Plan{}
	require.ErrorIs(t, p.expand(&s, &ev), ErrCollision)
	ev.Objects[0].Address = ""
	require.ErrorIs(t, p.expand(&s, &ev), ErrUnsupported)
	ev.Objects[0].Address = "a.c"
	require.NoError(t, p.expand(&s, &ev))
	require.NoError(t, p.bindInputs(nil))
	require.Equal(t, missingMethod, p.Targets[0].Method)
	mapping := Mapping{Unit: "unit", Component: "app", Directory: "app", Imports: []Import{{Address: "a.c", ID: "second"}, {Address: "a.b", ID: "first"}}}
	require.NoError(t, p.bindInputs([]Mapping{mapping}))
	require.Equal(t, "first", p.Targets[0].imports[0].ID)
	for _, config := range []string{`module "child" {}`, `module "child" {source=var.path}`, `module "child" {source=null}`, `module "child" {source=42}`, `module "child" {source="../escape"}`} {
		require.False(t, safeConfiguration("main.tf", []byte(config)))
	}
}
