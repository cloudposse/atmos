package terraform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/stretchr/testify/require"
)

func TestPlanBoundaries(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	inv := Inventory{Report: protocol.Report{Units: []protocol.Unit{{Kind: "workspaces", ID: "ws", Revision: "sv"}}}}
	sel := Selection{Workspaces: Filter{All: true}}
	ev := adoption.Evidence{Identity: "serial-and-lineage", State: &adoption.StateVersion{ID: "sv"}, Revision: "sv", Digest: strings.Repeat("a", 64)}
	fetch := func(ctx context.Context, _ *adoption.Request) (*adoption.Evidence, error) { return &ev, ctx.Err() }
	dest := Destination{Backend: "local", Engine: "terraform"}
	preview := func() (*Plan, error) { return inv.Preview(ctx, "demo", &sel, &dest, fetch) }
	p, err := preview()
	require.NoError(t, err)
	require.NoError(t, p.BindProject(base))
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.Contains(t, string(raw), "opaque-snapshot")
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	ev.Objects = []adoption.Object{{Address: "unsupported"}}
	_, err = preview()
	require.ErrorIs(t, err, ErrUnsupported)
	ev.Objects = nil
	ev.Snapshot = []byte("unexpected bytes")
	_, err = preview()
	require.ErrorIs(t, err, ErrChanged)
	require.NoError(t, os.MkdirAll(filepath.Join(base, ".atmos", "migrations", "demo"), 0o700))
	r := Run{Base: base, Approve: p.Digest, Fetch: fetch, Store: localStore(base)}
	key := p.Targets[0].Key
	require.NoError(t, r.Store.Create(ctx, key, []byte("occupied")))
	require.ErrorIs(t, p.Execute(ctx, &r), ErrCollision)
	data, err := r.Store.Read(ctx, key)
	require.NoError(t, err)
	require.Equal(t, "occupied", string(data))
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
}

func TestDestinationInference(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(base, "atmos.yaml"), []byte(scaffold), 0o600))
	dir := filepath.Join(base, "stacks", "deploy")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	const stack = `components:
  terraform:
    demo:
      backend_type: azurerm
      backend:
        azurerm:
          storage_account_name: example
          container_name: states
          subscription_id: guid
          resource_group_name: rg
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "one.yaml"), []byte(stack), 0o600))
	d, err := ExistingDestination(base)
	require.NoError(t, err)
	require.Equal(t, Destination{Backend: "azurerm", Account: "example", Container: "states", Subscription: "guid", ResourceGroup: "rg"}, d)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "two.yaml"), []byte(strings.Replace(stack, "example", "other", 1)), 0o600))
	_, err = ExistingDestination(base)
	require.ErrorIs(t, err, ErrTarget)
}

func TestReviewedImportCoverage(t *testing.T) {
	const address = `module.child[0].example_resource.name["east"]`
	item := Mapping{Unit: "deployment", Component: "component.app", Directory: "app", Imports: []Import{{Address: address, ID: "independent-review"}}}
	preview := func(inputs ...Mapping) (*Plan, error) {
		p := &Plan{Targets: []Target{{Selection: adoption.Selection{ID: item.Unit}, Component: item.Component, Addresses: []string{address}}}}
		return p, p.bindInputs(inputs)
	}
	p, err := preview(item)
	require.NoError(t, err)
	data, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(data), "independent-review")
	for _, bad := range []Mapping{
		{Unit: "different", Component: item.Component, Directory: item.Directory, Imports: item.Imports},
		{Unit: item.Unit, Component: item.Component, Directory: "../escape", Imports: item.Imports},
		{Unit: item.Unit, Component: item.Component, Directory: item.Directory},
		{Unit: item.Unit, Component: item.Component, Directory: item.Directory, Imports: []Import{{Address: address}}},
		{Unit: item.Unit, Component: item.Component, Directory: item.Directory, Imports: []Import{{Address: "wrong.address", ID: "incorrect"}}},
	} {
		_, err = preview(bad)
		require.ErrorIs(t, err, ErrInputs)
	}
	_, err = preview(item, item)
	require.ErrorIs(t, err, ErrInputs)
}

func TestOriginalConfigurationIsolation(t *testing.T) {
	for _, src := range []string{
		`terraform { backend "s3" {} }`,
		"terraform {\n cloud {}\n}",
		`module "escaped" {source="../outside"}`,
		`module "remote" {source="https://example.org/module"}`,
	} {
		require.False(t, safeConfiguration("main.tf", []byte(src)))
	}
	require.False(t, safeConfiguration("main.tf.json", []byte(`{"terraform":{"backend":{"s3":{}}}}`)))
	require.True(t, safeConfiguration("main.tf", []byte(`module "internal" {source="./child"}`)))
	base := t.TempDir()
	path := filepath.Join(base, "mapping.json")
	require.NoError(t, createFile(base, "mapping.json", []byte(`[{"unit":"ws","directory":"service"}]`)))
	got, err := ReadInputs(path)
	require.NoError(t, err)
	require.Equal(t, "service", got[0].Directory)
	makePublic(t, path)
	_, err = ReadInputs(path)
	require.ErrorIs(t, err, ErrInputs)
}

func TestReceiptScope(t *testing.T) {
	for _, method := range []string{importMethod, archiveMethod} {
		p := Plan{Digest: "mixed", Project: "demo", Organization: "org", Destination: Destination{Backend: "local", Engine: "terraform"}}
		target := Target{Method: method, Selection: adoption.Selection{ID: "unit", Revision: "rev"}, Name: "target", Key: "key", Fingerprint: "source", ConfigurationDigest: "configuration", ImportDigest: "imports", State: &adoption.StateVersion{ID: "version"}}
		before := p.receipt(&target)
		p.Digest = "narrow"
		require.Equal(t, before, p.receipt(&target))
		for _, change := range []func(*Target){
			func(v *Target) { v.ConfigurationDigest = "other" },
			func(v *Target) { v.ImportDigest = "other" },
			func(v *Target) { v.Selection.Revision = "other" },
			func(v *Target) { v.Fingerprint = "other" },
			func(v *Target) { v.Key = "other" },
			func(v *Target) { v.State = &adoption.StateVersion{ID: "other"} },
		} {
			changed := target
			change(&changed)
			require.NotEqual(t, before, p.receipt(&changed))
		}
		p.Destination.Engine = "tofu"
		require.NotEqual(t, before, p.receipt(&target))
	}
}

func TestGeneratedStackNameAndIndent(t *testing.T) {
	const key = ".atmos/states/adopt-abc/terraform.tfstate"
	p := Plan{Destination: Destination{Backend: "local", Engine: "tofu"}, Files: map[string]string{}, Targets: []Target{
		{Name: "adopt-abc", Directory: "payments", Stack: "dev", Key: key},
		{Name: "adopt-def", Directory: "network", Stack: "dev", Key: ".atmos/states/adopt-def/terraform.tfstate"},
	}}
	require.NoError(t, p.render())
	stack := p.Files["stacks/deploy/dev.yaml"]
	require.Contains(t, stack, "components:\n  terraform:\n    network:\n")
	require.Contains(t, stack, "      command: tofu\n")
	require.Contains(t, stack, "    payments:\n")
	require.NotContains(t, p.Files, "stacks/deploy/payments.yaml")
	require.Contains(t, stack, "name: dev\n")
	require.NotContains(t, stack, "stage:")
	require.NotContains(t, scaffold, "name_template:")
	require.NotContains(t, p.Files, "stacks/deploy/adopt-abc.yaml")
	require.Equal(t, key, p.Targets[0].Key)
}

func TestGeneratedFileCollisionIdentifiesPath(t *testing.T) {
	base := t.TempDir()
	const name = "stacks/deploy/dev.yaml"
	require.NoError(t, createFile(base, name, []byte("private file contents")))
	p := Plan{Files: map[string]string{name: "name: dev\n"}}
	err := p.checkFiles(base, false)
	require.ErrorIs(t, err, ErrCollision)
	require.ErrorContains(t, err, name)
	require.NotContains(t, err.Error(), "private file contents")
}

func TestSharedStackRetry(t *testing.T) {
	base := t.TempDir()
	i := workspaceInventory()
	d := Destination{Backend: localBackend, Engine: "terraform"}
	s := Selection{Workspaces: Filter{IDs: []string{"ws-a", "ws-b"}}, Inputs: []Mapping{{Unit: "ws-a", Directory: "payments", Stack: "dev"}, {Unit: "ws-b", Directory: "network", Stack: "dev"}}}
	fetch := func(_ context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		if len(s.Retry) > 0 && q.Selection.ID != "ws-a" {
			return nil, ErrSelection
		}
		return &adoption.Evidence{Revision: q.Selection.Revision, State: &adoption.StateVersion{ID: q.Selection.Revision}, Digest: strings.Repeat("a", 64)}, nil
	}
	full, err := i.Preview(t.Context(), "demo", &s, &d, fetch)
	require.NoError(t, err)
	const name = "stacks/deploy/dev.yaml"
	require.NoError(t, createFile(base, name, []byte(full.Files[name])))
	s.Retry = []string{"ws-a"}
	retry, err := i.Preview(t.Context(), "demo", &s, &d, fetch)
	require.NoError(t, err)
	require.Len(t, retry.Targets, 1)
	require.Equal(t, full.Files[name], retry.Files[name])
	require.NotContains(t, retry.Files, "components/terraform/network/backend.tf.json")
	require.NoError(t, retry.checkGeneratedFile(base, name, false))
	require.NoError(t, os.WriteFile(filepath.Join(base, name), []byte(full.Files[name]+"# edited"), 0o600))
	require.ErrorIs(t, retry.checkGeneratedFile(base, name, false), ErrCollision)
}

func TestStandaloneExportPaths(t *testing.T) {
	base := t.TempDir()
	target := func(name string) Target {
		return Target{Method: snapshotMethod, Selection: adoption.Selection{Kind: workspaceUnit, Name: name}}
	}
	p := Plan{Destination: Destination{Backend: localBackend}, Targets: []Target{target("payments")}}
	for _, key := range []string{"../state.tfstate", "/state.tfstate", ".terraform/terraform.tfstate", "a//b.tfstate", "state.json", "a/../b.tfstate"} {
		require.ErrorIs(t, p.LocalExport(base, key, true), ErrTarget)
	}
	require.NoError(t, p.LocalExport(base, "exports/one.tfstate", true))
	require.Equal(t, "exports/one.tfstate", p.Targets[0].BackendKey)
	require.NoError(t, os.WriteFile(filepath.Join(base, "terraform.tfstate"), []byte("existing"), 0o600))
	require.ErrorIs(t, p.LocalExport(base, "terraform.tfstate", true), ErrCollision)
	require.NoError(t, p.LocalExport(base, "terraform.tfstate", false))
	p.Targets = append(p.Targets, target("network"))
	require.ErrorIs(t, p.LocalExport(base, "shared.tfstate", true), ErrTarget)
	require.NoError(t, p.LocalExport(base, "{workspace}.tfstate", true))
	require.Equal(t, "payments.tfstate", p.Targets[0].Key)
	require.Equal(t, "network.tfstate", p.Targets[1].Key)
	p.Targets[1] = target("PAYMENTS")
	require.ErrorIs(t, p.LocalExport(base, "{workspace}.tfstate", true), ErrCollision)
	p.Targets[1] = target("a/b")
	require.ErrorIs(t, p.LocalExport(base, "{workspace}.tfstate", true), ErrTarget)
	p.Targets = p.Targets[:1]
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(base, "link")))
	require.ErrorIs(t, p.LocalExport(base, "link/out.tfstate", true), ErrCollision)
	require.NoError(t, os.Mkdir(filepath.Join(base, ".terraform"), 0o700))
	require.ErrorIs(t, p.LocalExport(base, "out.tfstate", true), ErrCollision)
}

func TestStandaloneExportRejectsUnmanagedFiles(t *testing.T) {
	base := t.TempDir()
	p := Plan{Destination: Destination{Backend: localBackend}, Targets: []Target{{Method: snapshotMethod, Selection: adoption.Selection{Kind: workspaceUnit, Name: "one"}}}}
	p.Targets[0].Method = archiveMethod
	require.ErrorIs(t, p.LocalExport(base, "out.tfstate", true), ErrTarget)
	p.Targets[0].Method = snapshotMethod
	require.NoError(t, os.WriteFile(filepath.Join(base, "main.tf"), nil, 0o600))
	require.ErrorIs(t, p.LocalExport(base, "out.tfstate", true), ErrCollision)
	base = t.TempDir()
	require.NoError(t, p.LocalExport(base, "out.tfstate", true))
	store := localStore(base)
	require.NoError(t, store.Create(t.Context(), "out.tfstate", []byte("other")))
	require.ErrorIs(t, store.Create(t.Context(), "out.tfstate", []byte("mine")), ErrCollision)
	got, err := store.Read(t.Context(), "out.tfstate")
	require.NoError(t, err)
	require.Equal(t, "other", string(got))
	require.NoError(t, os.Symlink(filepath.Join(base, "out.tfstate"), filepath.Join(base, "alias")))
	_, err = store.Read(t.Context(), "alias")
	require.ErrorIs(t, err, ErrCollision)
}

func TestReadPrivateRejectsReplacementAndGrowth(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, createFile(base, "first", []byte("first")))
	require.NoError(t, createFile(base, "other", []byte("other")))
	first := filepath.Join(base, "first")
	info, err := os.Lstat(first)
	require.NoError(t, err)
	_, err = readPrivate(filepath.Join(base, "other"), info, info.Size())
	require.ErrorIs(t, err, ErrCollision)
	_, err = readPrivate(first, info, info.Size()-1)
	require.ErrorIs(t, err, ErrCollision)
}

func TestPreviewRejectsAmbiguousSharedStackInputs(t *testing.T) {
	i := workspaceInventory()
	d := Destination{Backend: localBackend, Engine: "terraform"}
	fetch := func(_ context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		return &adoption.Evidence{Revision: q.Selection.Revision, State: &adoption.StateVersion{ID: q.Selection.Revision}, Digest: strings.Repeat("a", 64)}, nil
	}
	s := Selection{Workspaces: Filter{IDs: []string{"ws-a", "ws-b"}}, Inputs: []Mapping{{Unit: "ws-a", Directory: "api", Stack: "dev"}, {Unit: "ws-b", Directory: "api", Stack: "dev"}}}
	for _, retry := range [][]string{nil, {"ws-a"}} {
		s.Retry = retry
		_, err := i.Preview(t.Context(), "demo", &s, &d, fetch)
		require.Error(t, err)
	}
	s.Retry = nil
	s.Inputs[1].Directory = "worker"
	s.Inputs[1].Stack = "Dev"
	_, err := i.Preview(t.Context(), "demo", &s, &d, fetch)
	require.Error(t, err)
}
