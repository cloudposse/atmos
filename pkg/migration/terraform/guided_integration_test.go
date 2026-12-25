//go:build integration

package terraform_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	core "github.com/cloudposse/atmos/pkg/migration"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/auth/identities/emulator"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/filelock"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

func writePrivate(t *testing.T, path string, b []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, b, 0o600))
}

func fixturePackage(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin")
	build := exec.CommandContext(t.Context(), "go", "test", "-c", "-o", bin, ".")
	build.Dir = "../../../plugins/hcp"
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))
	manifest, err := os.ReadFile(filepath.Join(build.Dir, "plugin.yaml"))
	require.NoError(t, err)
	writePrivate(t, filepath.Join(root, "plugin.yaml"), manifest)
	binary, err := os.ReadFile(bin)
	require.NoError(t, err)
	home := t.TempDir()
	t.Setenv("HOME", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	t.Setenv("XDG_CONFIG_HOME", home)
	policy := fmt.Sprintf(`{"hcp":{"source":"hcp","path":%q,"sha256":"%x","host":"app.terraform.io"}}`, root, sha256.Sum256(binary))
	writePrivate(t, filepath.Join(home, ".config", "atmos", "migration.json"), []byte(policy))
	writePrivate(t, fixtureLoginPath(t, home), []byte(`{"credentials":{"other.invalid":{"token":"decoy"},"app.terraform.io":{"token":"synthetic-read-token"}}}`))
	return root
}

func external(t *testing.T, bin, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + t.TempDir(), "CHECKPOINT_DISABLE=1", "TF_CLI_CONFIG_FILE=" + os.Getenv("TF_CLI_CONFIG_FILE"), "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_EC2_METADATA_DISABLED=true"}
	b, err := cmd.Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		t.Fatal(string(e.Stderr))
	}
	require.NoError(t, err)
	return b
}

const (
	stampAddress    = `module.child["prod"].module.clock.time_static.stamp["private"]`
	devStampAddress = `module.child["dev"].module.clock.time_static.stamp["private"]`
	devStampID      = "2023-03-03T01:02:03Z"
	keyedAddress    = `random_id.two["blue"]`
	stampID         = "2022-02-02T01:02:03Z"
	randomRoot      = `terraform {
 required_providers {
  random = { source = "registry.terraform.io/hashicorp/random", version = "3.7.2" }
 }
}
resource "random_id" "two" {
 for_each = toset(["blue"])
 byte_length = 3
}
`
	clockModule = `terraform {
 required_providers {
  time = { source = "registry.terraform.io/hashicorp/time", version = "0.13.1" }
 }
}
variable "timestamp" { type = string }
resource "time_static" "stamp" {
 for_each = { private = var.timestamp }
 triggers = {}
 rfc3339 = each.value
}
`
)

func original(t *testing.T, dir string, random, clock bool) {
	t.Helper()
	var root string
	if random {
		root = randomRoot
	}
	if clock {
		root += `module "child" {
 source = "./child"
 for_each = {
  prod = "2022-02-02T01:02:03Z"
  dev = "2023-03-03T01:02:03Z"
 }
 timestamp = each.value
}
`
		writePrivate(t, filepath.Join(dir, "child", "main.tf"), []byte(`variable "timestamp" { type = string }
module "clock" {
 source = "./clock"
 timestamp = var.timestamp
}
`))
		writePrivate(t, filepath.Join(dir, "child", "clock", "main.tf"), []byte(clockModule))
	}
	writePrivate(t, filepath.Join(dir, "main.tf"), []byte(root))
}

func seed(t *testing.T, root, bin string) {
	t.Helper()
	dir := t.TempDir()
	original(t, dir, true, true)
	external(t, bin, dir, "init", "-input=false")
	external(t, bin, dir, "import", keyedAddress, "BwgJ")
	writePrivate(t, filepath.Join(root, "older"), external(t, bin, dir, "state", "pull"))
	external(t, bin, dir, "import", stampAddress, stampID)
	external(t, bin, dir, "import", devStampAddress, devStampID)
	writePrivate(t, filepath.Join(root, "snapshot"), external(t, bin, dir, "state", "pull"))
	for _, file := range []string{"snapshot", "older"} {
		raw, err := os.ReadFile(filepath.Join(root, file))
		require.NoError(t, err)
		var identity struct {
			Serial  int64
			Lineage string
		}
		require.NoError(t, json.Unmarshal(raw, &identity))
		attrs, err := json.Marshal(map[string]any{"serial": identity.Serial, "lineage": identity.Lineage, "sha256": fmt.Sprintf("%x", sha256.Sum256(raw)), "terraform-version": "1.9.8", "state-version": 4})
		require.NoError(t, err)
		writePrivate(t, filepath.Join(root, file+".meta"), attrs)
	}
}

func originals(t *testing.T, base string) []migration.Mapping {
	t.Helper()
	dir := filepath.Join(base, "components", "terraform")
	original(t, filepath.Join(dir, "workspace"), true, true)
	original(t, filepath.Join(dir, "network"), false, true)
	original(t, filepath.Join(dir, "app"), true, false)
	return []migration.Mapping{
		{Unit: "ws-z", Directory: "workspace"},
		{Unit: "std-api", Component: "component.network", Directory: "network", Imports: []migration.Import{{Address: stampAddress, ID: stampID}, {Address: devStampAddress, ID: devStampID}}},
		{Unit: "std-api", Component: "component.app", Directory: "app", Imports: []migration.Import{{Address: keyedAddress, ID: "BAUG"}}},
	}
}

type loopback string

func (endpoint loopback) ResolveEmulator(context.Context, string) (map[string]string, []byte, error) {
	return map[string]string{"AWS_ENDPOINT_URL": string(endpoint), "AWS_REGION": "us-east-1", "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test"}, nil, nil
}

func floci(t *testing.T, d *migration.Destination, endpoint string) migration.Store {
	t.Helper()
	require.Regexp(t, `^http://127\.0\.0\.1:[0-9]+$`, endpoint)
	env, _, _ := loopback(endpoint).ResolveEmulator(t.Context(), "")
	for k, v := range env {
		t.Setenv(k, v)
	}
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")
	t.Setenv("AWS_ENDPOINT_URL_S3", endpoint)
	t.Setenv("AWS_ENDPOINT_URL_STS", endpoint)
	id, err := emulator.New("local-aws", &schema.Identity{Kind: types.IdentityKindAWSEmulator, Emulator: "local/aws"})
	require.NoError(t, err)
	id.SetEmulatorResolver(loopback(endpoint))
	ac := &schema.AuthContext{}
	require.NoError(t, id.PostAuthenticate(t.Context(), &types.PostAuthenticateParams{AuthContext: ac, StackInfo: &schema.ConfigAndStacksInfo{}, ProviderName: "local-aws", IdentityName: "local-aws"}))
	require.Equal(t, endpoint, ac.AWS.EndpointURL)
	return migration.EmulatorStore(t.Context(), d, ac)
}

func TestGuided(t *testing.T) {
	if os.Getenv("ATMOS_MIGRATION_E2E") != "1" {
		t.Skip("requires installed engines, provider mirror and isolated Floci")
	}
	endpoint := startFloci(t)
	require.NotEmpty(t, os.Getenv("TF_CLI_CONFIG_FILE"))
	root := fixturePackage(t)
	for _, bin := range []string{"terraform", "tofu"} {
		t.Run(bin, func(t *testing.T) {
			seed(t, root, bin)
			t.Run("final", func(t *testing.T) { finalCopy(t, root, bin, endpoint) })
			for _, kind := range []string{"local", "s3"} {
				t.Run(kind, func(t *testing.T) {
					ctx := t.Context()
					base := t.TempDir()
					cfg := &schema.AtmosConfiguration{BasePath: base}
					sources, err := bootstrap.MigrationSources(ctx, cfg)
					require.NoError(t, err)
					require.Len(t, sources, 1)
					source := sources[0]
					token, err := source.ReadGrant(nil, migration.Login)
					require.NoError(t, err)
					report, err := source.Discover(ctx, cfg, "acme", token)
					inv := (*migration.Inventory)(report)
					require.NoError(t, err)
					require.NoError(t, core.Save(base, "demo", report))
					fetch := func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
						return migration.Evidence(ctx, cfg, &source, token, q)
					}
					if kind == "local" {
						copyOnly(t, inv, fetch, bin)
						rejectUnsupportedImport(t, inv, fetch, bin)
					}
					selection := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}, Stacks: migration.Filter{IDs: []string{"st-dev"}}, Deployments: migration.Filter{All: true}}
					selection.Inputs = originals(t, base)
					dest := migration.Destination{Backend: kind, Engine: bin}
					if kind == "s3" {
						dest.Bucket = "guided-" + bin
						dest.Region = "us-east-1"
						dest.ExpectedAccount = "000000000000"
					}
					p, err := inv.Preview(ctx, "demo", &selection, &dest, fetch)
					require.NoError(t, err)
					require.NoError(t, p.BindProject(base))
					require.Len(t, p.Targets, 3)
					require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
					open := func() migration.Store {
						if kind == "s3" {
							return floci(t, &dest, endpoint)
						}
						store, err := dest.OpenStore(ctx, base, cfg)
						require.NoError(t, err)
						return store
					}
					r := &migration.Run{Base: base, Fetch: fetch, Store: open()}
					migration.UseMirror(r, os.Getenv("TF_CLI_CONFIG_FILE"))
					require.ErrorIs(t, p.Execute(ctx, r), migration.ErrChanged)
					r.Approve = p.Digest
					unlock, ok, err := filelock.New(filepath.Join(base, ".atmos", "migrations", "adoption.lock")).TryExclusive()
					require.NoError(t, err)
					require.True(t, ok)
					require.ErrorIs(t, p.Execute(ctx, r), migration.ErrLocked)
					unlock()
					r.Fetch = func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
						return &adoption.Evidence{Revision: "changed"}, nil
					}
					require.ErrorIs(t, p.Execute(ctx, r), migration.ErrChanged)
					require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
					r.Fetch = fetch
					create := r.Store.Create
					r.Store.Create = func(ctx context.Context, k string, b []byte) error {
						require.NoError(t, create(ctx, k, b))
						return migration.ErrStorage
					}
					require.ErrorIs(t, p.Execute(ctx, r), migration.ErrStorage)
					require.FileExists(t, filepath.Join(base, "atmos.yaml"))
					r.Store = open()
					next, err := inv.Preview(ctx, "demo", &selection, &dest, fetch)
					require.NoError(t, err)
					require.NoError(t, next.BindProject(base))
					require.Equal(t, p.Digest, next.Digest)
					p = next
					require.NoError(t, p.Execute(ctx, r))
					// A competing create cannot replace even a single byte.
					require.NoError(t, create(ctx, "collision", []byte("original")))
					require.Error(t, create(ctx, "collision", []byte("replacement")))
					original, err := r.Store.Read(ctx, "collision")
					require.NoError(t, err)
					require.Equal(t, "original", string(original))
					inferred, err := migration.ExistingDestination(base)
					require.NoError(t, err)
					require.Equal(t, kind, inferred.Backend)
					require.Equal(t, dest.Bucket, inferred.Bucket)
					r.Store = open()
					r.Store.Create = func(context.Context, string, []byte) error { t.Fatal("rewrote destination"); return nil }
					require.NoError(t, p.Execute(ctx, r))
					r.VerifyOnly = true
					require.NoError(t, p.Execute(ctx, r))
					for j := range p.Targets {
						target := &p.Targets[j]
						freshRead(t, base, endpoint, &dest, target)
						if kind == "s3" {
							lock, err := r.Store.Read(ctx, target.Key+".tflock")
							require.NoError(t, err)
							require.Nil(t, lock)
						}
					}
					if kind == "s3" {
						require.NoError(t, create(ctx, p.Targets[0].Key+".tflock", []byte("held")))
						require.ErrorIs(t, p.Execute(ctx, r), migration.ErrLocked)
					}
				})
			}
		})
	}
}

func startFloci(t *testing.T) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", "run", "--pull=never", "--rm", "-d", "-p", "127.0.0.1::4566", "mirror.gcr.io/floci/floci:2.2.0").Output()
	require.NoError(t, err)
	id := strings.TrimSpace(string(out))
	require.Regexp(t, `^[a-f0-9]{64}$`, id)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, exec.CommandContext(ctx, "docker", "rm", "-f", id).Run())
	})
	out, err = exec.CommandContext(t.Context(), "docker", "port", id, "4566/tcp").Output()
	require.NoError(t, err)
	endpoint := "http://" + strings.TrimSpace(string(out))
	require.Regexp(t, `^http://127\.0\.0\.1:[0-9]+$`, endpoint)
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	require.Eventually(t, func() bool {
		resp, err := client.Get(endpoint)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	}, 30*time.Second, 200*time.Millisecond)
	return endpoint
}

type resourceView struct {
	Resources []struct {
		Address string
		Values  struct{ ID string }
	}
	Children []resourceView `json:"child_modules"`
}

func (v *resourceView) collect(m map[string]string) {
	for _, r := range v.Resources {
		m[r.Address] = r.Values.ID
	}
	for i := range v.Children {
		v.Children[i].collect(m)
	}
}

func freshRead(t *testing.T, base, endpoint string, d *migration.Destination, target *migration.Target) {
	t.Helper()
	src := filepath.Join(base, "components", "terraform", target.Directory)
	dir := filepath.Join(base, "fresh", "terraform", target.Directory)
	require.NoError(t, os.CopyFS(dir, os.DirFS(src)))
	args := []string{"init", "-input=false"}
	if d.Backend == "s3" {
		for _, arg := range []string{`endpoints={s3="` + endpoint + `"}`, "skip_credentials_validation=true", "skip_requesting_account_id=true", "skip_metadata_api_check=true", "use_path_style=true", "skip_region_validation=true"} {
			args = append(args, "-backend-config="+arg)
		}
	}
	external(t, d.Engine, dir, args...)
	if target.Workspace != "default" {
		external(t, d.Engine, dir, "workspace", "select", target.Workspace)
	}
	var view struct {
		Values struct {
			Root resourceView `json:"root_module"`
		}
	}
	require.NoError(t, json.Unmarshal(external(t, d.Engine, dir, "show", "-json"), &view))
	got := map[string]string{}
	view.Values.Root.collect(got)
	expected := map[string]map[string]string{
		"workspace": {keyedAddress: "BwgJ", stampAddress: stampID, devStampAddress: devStampID},
		"network":   {stampAddress: stampID, devStampAddress: devStampID},
		"app":       {keyedAddress: "BAUG"},
	}
	require.Equal(t, expected[target.Directory], got)
	external(t, d.Engine, dir, "plan", "-input=false", "-detailed-exitcode")
}

// The same assessment can first preserve opaque state and later verify
// configuration without writing that state a second time.
func copyOnly(t *testing.T, inv *migration.Inventory, fetch migration.Fetch, bin string) {
	t.Helper()
	ctx := t.Context()
	base := t.TempDir()
	require.NoError(t, core.Save(base, "copy", (*core.Inventory)(inv)))
	sel := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}}
	dest := migration.Destination{Backend: "local", Engine: bin}
	store, err := dest.OpenStore(ctx, base, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	run := &migration.Run{Base: base, Store: store, Fetch: fetch}
	migration.UseMirror(run, os.Getenv("TF_CLI_CONFIG_FILE"))
	preview := func() *migration.Plan {
		p, err := inv.Preview(ctx, "copy", &sel, &dest, fetch)
		require.NoError(t, err)
		require.NoError(t, p.BindProject(base))
		run.Approve = p.Digest
		return p
	}
	p := preview()
	require.Zero(t, p.ConfiguredCount())
	require.Empty(t, p.Files)
	require.NoError(t, p.Execute(ctx, run))
	copied, err := store.Read(ctx, p.Targets[0].Key)
	require.NoError(t, err)
	ev, err := fetch(ctx, &adoption.Request{Organization: inv.Organization, Selection: p.Targets[0].Selection, IncludeSnapshot: true})
	require.NoError(t, err)
	require.True(t, bytes.Equal(ev.Snapshot, copied))
	run.Store.Create = func(context.Context, string, []byte) error { t.Fatal("unexpected state rewrite"); return nil }
	run.VerifyOnly = true
	require.NoError(t, p.Execute(ctx, run))
	run.VerifyOnly = false
	sel.Inputs = originals(t, base)[:1]
	path := filepath.Join(base, "components", "terraform", "workspace", "main.tf")
	originalBytes, err := os.ReadFile(path)
	require.NoError(t, err)
	writePrivate(t, path, bytes.Replace(originalBytes, []byte("byte_length = 3"), []byte("byte_length = 9"), 1))
	changed := preview()
	require.ErrorIs(t, changed.Execute(ctx, run), migration.ErrVerify)
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	writePrivate(t, path, originalBytes)
	require.ErrorIs(t, changed.Execute(ctx, run), migration.ErrChanged)
	reviewed := preview()
	require.Equal(t, 1, reviewed.ConfiguredCount())
	require.NoError(t, reviewed.Execute(ctx, run))
}

func rejectUnsupportedImport(t *testing.T, inv *migration.Inventory, fetch migration.Fetch, bin string) {
	t.Helper()
	ctx := t.Context()
	base := t.TempDir()
	require.NoError(t, core.Save(base, "bad", (*core.Inventory)(inv)))
	dest := migration.Destination{Backend: "local", Engine: bin}
	sel := migration.Selection{Stacks: migration.Filter{IDs: []string{"st-dev"}}, Deployments: migration.Filter{All: true}}
	p, err := inv.Preview(ctx, "bad", &sel, &dest, fetch)
	require.NoError(t, err)
	require.NoError(t, p.BindProject(base))
	store, err := dest.OpenStore(ctx, base, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	run := &migration.Run{Base: base, Store: store, Fetch: fetch, Approve: p.Digest}
	migration.UseMirror(run, os.Getenv("TF_CLI_CONFIG_FILE"))
	require.ErrorIs(t, p.Execute(ctx, run), migration.ErrInputs)
	sel.Inputs = originals(t, base)[1:]
	sel.Inputs[0].Imports[0].ID = "not-a-timestamp"
	p, err = inv.Preview(ctx, "bad", &sel, &dest, fetch)
	require.NoError(t, err)
	require.NoError(t, p.BindProject(base))
	run.Approve = p.Digest
	require.ErrorIs(t, p.Execute(ctx, run), migration.ErrVerify)
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	for i := range p.Targets {
		data, err := store.Read(ctx, p.Targets[i].Key)
		require.NoError(t, err)
		require.Nil(t, data)
	}
}

func finalCopy(t *testing.T, root, bin, endpoint string) {
	t.Helper()
	ctx := t.Context()
	base := t.TempDir()
	cfg := &schema.AtmosConfiguration{BasePath: base}
	sources, err := bootstrap.MigrationSources(ctx, cfg)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	source := sources[0]
	token, err := source.ReadGrant(nil, migration.Login)
	require.NoError(t, err)
	report, err := source.Discover(ctx, cfg, "acme", token)
	inv := (*migration.Inventory)(report)
	require.NoError(t, err)
	require.NoError(t, core.Save(base, "demo", report))
	fetch := func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		return migration.Evidence(ctx, cfg, &source, token, q)
	}
	dest := migration.Destination{Backend: "s3", Engine: bin, Bucket: "final-" + bin, Region: "us-east-1", ExpectedAccount: "000000000000", History: true, Final: true, KeyTemplate: "live/{workspace}/state", Workspace: "{workspace}", WorkspacePrefix: "teams"}
	sel := migration.Selection{Workspaces: migration.Filter{All: true}, Tags: []string{"infra"}, Include: []string{"z*"}, Inputs: originals(t, base)[:1]}
	p, err := inv.Preview(ctx, "demo", &sel, &dest, fetch)
	require.NoError(t, err)
	require.NoError(t, p.BindProject(base))
	require.Len(t, p.Targets, 2)
	require.Equal(t, "teams/z/live/z/state", p.Targets[0].Key)
	require.Equal(t, "history/ws-z/sv-0.tfstate", p.Targets[1].Key)
	store := floci(t, &dest, endpoint)
	for _, name := range []string{"snapshot", "older"} {
		other := "snapshot"
		if name == other {
			other = "older"
		}
		path := filepath.Join(root, name)
		correct, err := os.ReadFile(path)
		require.NoError(t, err)
		wrong, err := os.ReadFile(filepath.Join(root, other))
		require.NoError(t, err)
		writePrivate(t, path, wrong)
		_, err = inv.Preview(ctx, "demo", &sel, &dest, fetch)
		guard := store
		guard.Identify = func(context.Context) error {
			t.Fatal("reached destination preflight with a swapped payload")
			return nil
		}
		attempt := &migration.Run{Base: base, Approve: p.Digest, Fetch: fetch, LockSource: true, Store: guard}
		executeErr := p.Execute(ctx, attempt)
		writePrivate(t, path, correct)
		require.ErrorIs(t, err, migration.ErrChanged)
		require.ErrorIs(t, executeErr, migration.ErrChanged)
	}
	run := &migration.Run{Base: base, Approve: p.Digest, Fetch: fetch}
	migration.UseMirror(run, os.Getenv("TF_CLI_CONFIG_FILE"))
	require.NoError(t, p.Rehearse(ctx, run))
	lock := filepath.Join(root, "source-lock")
	require.NoFileExists(t, lock)
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	require.ErrorIs(t, p.Execute(ctx, run), migration.ErrExclusive)
	run.LockSource = true
	run.Store = store
	writePrivate(t, lock, []byte("foreign"))
	require.ErrorIs(t, p.Execute(ctx, run), migration.ErrExclusive)
	data, err := os.ReadFile(lock)
	require.NoError(t, err)
	require.Equal(t, "foreign", string(data))
	require.NoError(t, os.Remove(lock))
	t.Cleanup(func() { _ = os.Remove(lock) })
	require.NoError(t, p.Execute(ctx, run))
	require.FileExists(t, lock)
	run.Store = floci(t, &dest, endpoint)
	require.NoError(t, p.Execute(ctx, run))
	run.VerifyOnly = true
	run.LockSource = false
	require.NoError(t, p.Execute(ctx, run))
	for i, file := range []string{"snapshot", "older"} {
		b, err := os.ReadFile(filepath.Join(root, file))
		require.NoError(t, err)
		key := p.Targets[i].Key
		got, err := run.Store.Read(ctx, key)
		require.NoError(t, err)
		require.True(t, bytes.Equal(b, got))
		metadata, err := run.Store.Read(ctx, key+".metadata.json")
		require.NoError(t, err)
		require.Contains(t, string(metadata), fmt.Sprintf("%x", sha256.Sum256(b)))
		require.Contains(t, string(metadata), p.Targets[i].State.ID)
	}
	freshRead(t, base, endpoint, &dest, &p.Targets[0])
	writePrivate(t, lock, []byte("changed-owner"))
	require.ErrorIs(t, p.Execute(ctx, run), migration.ErrExclusive)
}

// TestLocalRetry uses only the synthetic source and an offline provider mirror.
func TestLocalRetry(t *testing.T) {
	if os.Getenv("ATMOS_MIGRATION_LOCAL_E2E") != "1" {
		t.Skip("requires installed engines and offline provider mirror")
	}
	require.NotEmpty(t, os.Getenv("TF_CLI_CONFIG_FILE"))
	root := fixturePackage(t)
	for _, bin := range []string{"terraform", "tofu"} {
		t.Run(bin, func(t *testing.T) {
			seed(t, root, bin)
			localRetry(t, root, bin)
			state := []byte(`{"version":4,"terraform_version":"1.6.0","serial":1,"lineage":"00000000-0000-0000-0000-000000000001","outputs":{"selected":{"value":"prod","type":"string"}},"resources":[]}`)
			require.NoError(t, migration.CheckWorkspaceFixture(t.Context(), bin, "prod", state))
			require.ErrorIs(t, migration.CheckWorkspaceFixture(t.Context(), bin, "default", state), migration.ErrVerify)
		})
	}
}

func localRetry(t *testing.T, root, bin string) {
	t.Helper()
	ctx := t.Context()
	base := t.TempDir()
	cfg := &schema.AtmosConfiguration{BasePath: base}
	sources, err := bootstrap.MigrationSources(ctx, cfg)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	source := sources[0]
	token, err := source.ReadGrant(nil, migration.Login)
	require.NoError(t, err)
	report, err := source.Discover(ctx, cfg, "acme", token)
	require.NoError(t, err)
	require.NoError(t, core.Save(base, "demo", report))
	fetch := func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		return migration.Evidence(ctx, cfg, &source, token, q)
	}
	dest := migration.Destination{Backend: "local", Engine: bin, History: true}
	selection := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}, Stacks: migration.Filter{IDs: []string{"st-dev"}}, Deployments: migration.Filter{All: true}, Inputs: originals(t, base)}
	preview := func() *migration.Plan {
		p, err := (*migration.Inventory)(report).Preview(ctx, "demo", &selection, &dest, fetch)
		require.NoError(t, err)
		require.NoError(t, p.BindProject(base))
		return p
	}
	p := preview()
	require.Len(t, p.Targets, 4)
	store, err := dest.OpenStore(ctx, base, cfg)
	require.NoError(t, err)
	r := &migration.Run{Base: base, Fetch: fetch, Store: store, Approve: p.Digest}
	migration.UseMirror(r, os.Getenv("TF_CLI_CONFIG_FILE"))
	// Lose the first import readback after a successful conditional write.
	var written string
	r.Store.Create = func(ctx context.Context, key string, data []byte) error {
		if err := store.Create(ctx, key, data); err != nil {
			return err
		}
		if r.Current == "std-api" {
			written = key
		}
		return nil
	}
	r.Store.Read = func(ctx context.Context, key string) ([]byte, error) {
		if written != "" && key == written {
			return nil, migration.ErrStorage
		}
		return store.Read(ctx, key)
	}
	require.ErrorIs(t, p.Execute(ctx, r), migration.ErrVerify)
	require.NotEmpty(t, written)
	r.Store = store
	selection.Retry = []string{"std-api"}
	retry := preview()
	require.NotEqual(t, p.Digest, retry.Digest)
	r.Approve = retry.Digest
	require.NoError(t, retry.Execute(ctx, r))
	r.Approve = p.Digest
	require.NoError(t, p.Execute(ctx, r))
	r.VerifyOnly = true
	for _, unit := range []string{"ws-z", "std-api"} {
		selection.Retry = []string{unit}
		narrow := preview()
		require.Len(t, narrow.Targets, 2)
		r.Approve = narrow.Digest
		require.NoError(t, narrow.Execute(ctx, r))
	}
	for i := range p.Targets {
		target := &p.Targets[i]
		if target.Directory != "" {
			freshRead(t, base, "", &dest, target)
		}
	}
	sharedRootAdoption(t, report, fetch, bin)
	rejectUnverifiableWorkspace(t, root, report, fetch, bin)
	largeSnapshot(t, root, report, fetch, bin)
}

func largeSnapshot(t *testing.T, root string, report *core.Inventory, fetch migration.Fetch, bin string) {
	t.Helper()
	path := filepath.Join(root, "snapshot")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	raw = append(raw, bytes.Repeat([]byte(" "), (13<<20)-len(raw))...)
	writePrivate(t, path, raw)
	metadata, err := os.ReadFile(path + ".meta")
	require.NoError(t, err)
	var attrs map[string]any
	require.NoError(t, json.Unmarshal(metadata, &attrs))
	attrs["sha256"] = fmt.Sprintf("%x", sha256.Sum256(raw))
	metadata, err = json.Marshal(attrs)
	require.NoError(t, err)
	writePrivate(t, path+".meta", metadata)
	selection := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}}
	dest := migration.Destination{Backend: "local", Engine: bin}
	inv := (*migration.Inventory)(report)
	p, err := inv.Preview(t.Context(), "demo", &selection, &dest, fetch)
	require.NoError(t, err)
	base := t.TempDir()
	require.NoError(t, p.BindProject(base))
	require.NoError(t, p.Rehearse(t.Context(), &migration.Run{Base: base, Fetch: fetch, Approve: p.Digest}))
	writePrivate(t, path, make([]byte, (16<<20)+1))
	_, err = inv.Preview(t.Context(), "demo", &selection, &dest, fetch)
	require.ErrorIs(t, err, migration.ErrTooLarge)
}

func fixtureLoginPath(t *testing.T, home string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", home)
		return filepath.Join(home, "terraform.d", "credentials.tfrc.json")
	}
	return filepath.Join(home, ".terraform.d", "credentials.tfrc.json")
}

func sharedRootAdoption(t *testing.T, report *core.Inventory, fetch migration.Fetch, bin string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	original(t, base, true, true)
	require.NoError(t, core.Save(base, "demo", report))
	originalPath := filepath.Join(base, "main.tf")
	before, err := os.ReadFile(originalPath)
	require.NoError(t, err)
	dest := migration.Destination{Backend: "local", Engine: bin}
	selection := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}, Inputs: []migration.Mapping{{Unit: "ws-z", Directory: "workspace"}}}
	preview := func() *migration.Plan {
		p, err := (*migration.Inventory)(report).Preview(t.Context(), "demo", &selection, &dest, fetch)
		require.NoError(t, err)
		require.NoError(t, p.BindOriginals(base, []migration.Original{{Path: base, Directory: "workspace", Unit: "ws-z"}}))
		return p
	}
	p := preview()
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	require.NoDirExists(t, filepath.Join(base, "components"))
	store, err := dest.OpenStore(t.Context(), base, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	run := &migration.Run{Base: base, Fetch: fetch, Store: store, Approve: p.Digest}
	migration.UseMirror(run, os.Getenv("TF_CLI_CONFIG_FILE"))
	require.NoError(t, p.Rehearse(t.Context(), run))
	require.NoError(t, p.Execute(t.Context(), run))
	resumed := preview()
	require.Equal(t, p.Digest, resumed.Digest)
	run.VerifyOnly = true
	require.NoError(t, resumed.Execute(t.Context(), run))
	freshRead(t, base, "", &dest, &resumed.Targets[0])
	after, err := os.ReadFile(originalPath)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func rejectUnverifiableWorkspace(t *testing.T, root string, report *core.Inventory, fetch migration.Fetch, bin string) {
	t.Helper()
	path := filepath.Join(root, "snapshot.meta")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	defer writePrivate(t, path, before)
	var attrs map[string]any
	require.NoError(t, json.Unmarshal(before, &attrs))
	delete(attrs, "sha256")
	delete(attrs, "md5")
	delete(attrs, "lineage")
	metadata, err := json.Marshal(attrs)
	require.NoError(t, err)
	writePrivate(t, path, metadata)
	sel := migration.Selection{Workspaces: migration.Filter{IDs: []string{"ws-z"}}}
	dest := migration.Destination{Backend: "local", Engine: bin}
	p, err := (*migration.Inventory)(report).Preview(t.Context(), "demo", &sel, &dest, fetch)
	require.NoError(t, err)
	require.Len(t, p.Targets, 1)
	require.Equal(t, "unverifiable", p.Targets[0].Identity)
	base := t.TempDir()
	store, err := dest.OpenStore(t.Context(), base, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	require.ErrorIs(t, p.Execute(t.Context(), &migration.Run{Base: base, Approve: p.Digest, Fetch: fetch, Store: store}), migration.ErrIdentity)
	require.NoFileExists(t, filepath.Join(base, p.Targets[0].Key))
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
}
