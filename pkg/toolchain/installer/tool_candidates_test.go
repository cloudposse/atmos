package installer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/verification"
)

func TestConfiguredAquaSourceSelectionAndOfflineIdentity(t *testing.T) {
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/demo" || r.URL.Path == "/demo.exe" {
			fmt.Fprint(w, "selected low source")
			return
		}
		binary := "other"
		if r.URL.Path == "/lower.yaml" {
			binary = "demo"
		}
		fmt.Fprintf(w, "packages:\n  - type: http\n    repo_owner: acme\n    repo_name: bundle\n    binary_name: %s\n    url: http://%s/%s\n    format: raw\n", binary, r.Host, binary)
	}))
	defer server.Close()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{
		{Name: "high", Type: "aqua", Source: server.URL + "/higher.yaml", Priority: 60},
		{Name: "low", Type: "aqua", Source: server.URL + "/lower.yaml", Priority: 20},
	}}}
	binDir := t.TempDir()
	inst := New(WithAtmosConfig(cfg), WithBinDir(binDir))
	_, _, err := inst.ResolveInstalledIdentity("demo", "1")
	require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
	require.Zero(t, requests.Load())
	for _, tc := range []struct{ spec, source, binary string }{{"demo", "low", "demo"}, {"other", "high", "other"}, {"aqua:acme/bundle", "high", "other"}} {
		bound, o, r, err := inst.BindToolSpec(tc.spec, "1")
		require.NoError(t, err)
		recipe, err := bound.FindTool(o, r, "1")
		require.NoError(t, err)
		require.Equal(t, tc.binary, recipe.BinaryName)
		require.Equal(t, tc.source, recipe.Registry)
		if tc.spec == "demo" {
			path, err := bound.Install(o, r, "1")
			require.NoError(t, err)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "selected low source", string(data))
		}
	}
	warm := requests.Load()
	server.Close()
	fresh := New(WithAtmosConfig(cfg), WithBinDir(binDir))
	o, r, err := fresh.ResolveInstalledIdentity("demo", "1")
	require.NoError(t, err)
	require.Equal(t, "acme/bundle", o+"/"+r)
	_, err = fresh.FindBinaryPath(o, r, "1")
	require.NoError(t, err)
	cfg.Toolchain.Registries[0].Source = server.URL + "/unseen.yaml"
	_, _, err = fresh.ResolveInstalledIdentity("demo", "1")
	require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
	require.Equal(t, warm, requests.Load())
}

func TestMiseConcreteToolCandidates(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cli.toml"), []byte(`backends=[{full="aqua:old/tool",max_version="2"}, {full="aqua:unsupported/tool",platforms=["invalid"]}, {full="aqua:new/tool",min_version="1.5"}, "aqua:new/tool", "aqua:unreachable/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Aliases: map[string]string{"alias": "mise:team/cli"}, Registries: []schema.ToolchainRegistry{{Type: "mise", Name: "team", Source: dir}}}}
	inst := New(WithAtmosConfig(cfg))
	for _, offline := range []bool{true, false} {
		candidates, err := inst.ToolCandidates("alias", offline)
		require.NoError(t, err)
		require.Len(t, candidates, 2)
		require.Equal(t, "old", candidates[0].Owner)
		require.Equal(t, "new", candidates[1].Owner)
		for _, tc := range []struct {
			version string
			first   bool
		}{{"1.4", true}, {"1.5", true}, {"2.0", false}} {
			require.Equal(t, tc.first, candidates[0].AcceptsVersion(tc.version))
			require.Equal(t, !tc.first, candidates[1].AcceptsVersion(tc.version))
			o, _, err := inst.ResolveInstalledIdentity("alias", tc.version)
			require.NoError(t, err)
			require.Equal(t, tc.first, o == "old")
		}
	}
}

func TestInstalledBindingsRejectAmbiguousAndMissingBinaries(t *testing.T) {
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Aliases: map[string]string{"loop": "loop"}}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
	manifest := map[string][]string{"loop": {"2"}}
	require.NoError(t, (&Installer{}).PreserveInstalledIdentities(manifest))
	require.Empty(t, (&Installer{}).installedCandidates("dev"))
	require.ErrorIs(t, inst.writeInstalledIdentity("loop", "1", "wrong/tool"), ErrInvalidToolSpec)
	_, _, ok := inst.readInstalledIdentity("loop", "1")
	require.False(t, ok)
	for _, entry := range []struct{ owner, version string }{{"older", "1"}, {"newer", "2"}} {
		p := inst.GetBinaryPath(entry.owner, "tool", entry.version, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, nil, 0o700))
		require.NoError(t, inst.writeInstalledIdentity("dev", entry.version, entry.owner+"/tool"))
	}
	_, _, ok = inst.readInstalledIdentity("dev", "present")
	require.False(t, ok, "an unpinned lookup cannot guess between two concrete providers")
	require.NoError(t, os.Remove(inst.GetBinaryPath("older", "tool", "1", "tool")))
	_, _, ok = inst.readInstalledIdentity("dev", "1")
	require.False(t, ok)
	o, r, ok := inst.readInstalledIdentity("dev", "")
	require.True(t, ok)
	require.Equal(t, "newer/tool", o+"/"+r)
	dir, err := inst.bindingDir("dev")
	require.NoError(t, err)
	invalid := filepath.Join(dir, "corrupt")
	for _, payload := range []string{"{", `{"ID":"../other","Version":"2"}`, `{"ID":"newer/tool","Version":"../2"}`} {
		require.NoError(t, os.WriteFile(invalid, []byte(payload), 0o600))
		_, ok := inst.loadBinding(invalid)
		require.False(t, ok)
	}
	require.Len(t, inst.installedCandidates("dev"), 1)
}

func TestIncompleteMetadataErrors(t *testing.T) {
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, UseLockFile: true}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "installed-bindings"), nil, 0o600))
	require.Error(t, inst.writeInstalledIdentity("selector", "1", "fixture/tool"))
	require.NoError(t, os.WriteFile(inst.binDir, nil, 0o600))
	_, err := inst.beginLockRecord(&registry.Tool{RepoOwner: "fixture", RepoName: "tool"}, "1", &verification.Result{Checksum: "verified"})
	require.Error(t, err)
	// Embedded NUL cannot denote a file on any supported platform.
	require.Error(t, inst.checkPendingLock("fixture", "tool", "1\x00"))
}

func TestRebindingToNativeRecipeDropsPreviousCatalog(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(`backends=[{full="aqua:org/demo",max_version="2.0.0"}]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{{Name: "team", Type: "mise", Priority: 300, Source: dir}, {Name: "native", Type: "atmos", Priority: 200, Tools: map[string]any{"org/demo": map[string]any{"type": "http", "url": "https://example.invalid/native"}}}}}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(dir))
	first, _, _, err := inst.BindToolSpec("demo", "1.9.0")
	require.NoError(t, err)
	source, id := first.BoundSource()
	require.Equal(t, "team", source)
	require.Equal(t, "aqua:org/demo", id)
	second, o, r, err := first.BindToolSpec("demo", "2.1.0")
	require.NoError(t, err)
	require.Equal(t, "org/demo", o+"/"+r)
	source, id = second.BoundSource()
	require.Empty(t, source)
	require.Empty(t, id)
}

func TestInstalledCandidatesRequireCommittedVersionRecord(t *testing.T) {
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
	binary := inst.GetBinaryPath("previous", "tool", "2", "tool")
	require.NoError(t, os.MkdirAll(filepath.Dir(binary), 0o700))
	require.NoError(t, os.WriteFile(binary, nil, 0o700))
	dir, err := inst.bindingDir("dev")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	payload := []byte(`{"ID":"previous/tool","Version":"2"}`)
	for _, file := range []string{".tmp-interrupted", fmt.Sprintf("%x", sha256.Sum256([]byte("1")))} {
		// Even completely written JSON is uncommitted until it has its version's filename.
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), payload, 0o600))
		require.Empty(t, inst.installedCandidates("dev"), file)
	}
	require.NoError(t, inst.writeInstalledIdentity("dev", "2", "previous/tool"))
	candidates := inst.installedCandidates("dev")
	require.Len(t, candidates, 1)
	require.True(t, candidates[0].AcceptsVersion("2"))
}

func TestPreserveLegacyLatestIdentity(t *testing.T) {
	root := t.TempDir()
	const name = "mise:team/dev"
	catalog := filepath.Join(root, "dev.toml")
	require.NoError(t, os.WriteFile(catalog, []byte(`backends=["aqua:fixture/tools/dev"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{{Name: "team", Type: "mise", Source: root}}}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
	binary := inst.GetBinaryPath("fixture", "tools/dev", "2.0", EnsureWindowsExeExtension("dev"))
	require.NoError(t, os.MkdirAll(filepath.Dir(binary), 0o700))
	require.NoError(t, os.WriteFile(binary, nil, 0o700))
	require.NoError(t, inst.CreateLatestFile("fixture", "tools/dev", "2.0"))
	require.Nil(t, inst.InstalledLatestVersion(name))
	require.NoError(t, inst.PreserveInstalledIdentities(map[string][]string{name: {"latest"}}))
	require.NoError(t, os.Remove(catalog))
	require.Equal(t, &InstalledToolVersion{"fixture", "tools/dev", "2.0"}, inst.InstalledLatestVersion(name))
	owner, repo, ok := inst.readInstalledIdentity(name, "2.0")
	require.True(t, ok)
	require.Equal(t, "fixture/tools/dev", owner+"/"+repo)
}

func TestBindingCacheRecovery(t *testing.T) {
	const name = "mise:team/dev"
	for _, scenario := range []string{"healthy-provider", "pending-migration", "preserve-exact", "aqua-latest"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, "dev.toml"), []byte(`backends=["aqua:new/tool"]`), 0o600))
			cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, UseLockFile: true, Registries: []schema.ToolchainRegistry{{Name: "team", Type: "mise", Source: root}}}}
			inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
			for _, v := range []struct{ o, v string }{{"old", "1"}, {"new", "1"}, {"new", "2"}} {
				path := inst.GetBinaryPath(v.o, "tool", v.v, EnsureWindowsExeExtension("tool"))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, nil, 0o700))
			}
			switch scenario {
			case "healthy-provider":
				require.NoError(t, inst.writeInstalledIdentity(name, "1", "old/tool"))
				require.NoError(t, inst.writeInstalledIdentity(name, "2", "new/tool"))
				require.NoError(t, os.WriteFile(inst.pendingLockMarker("old", "tool", "1"), nil, 0o600))
				o, r, ok := inst.readInstalledIdentity(name, "present")
				require.True(t, ok)
				require.Equal(t, "new/tool", o+"/"+r)
			case "pending-migration":
				require.NoError(t, os.WriteFile(inst.pendingLockMarker("new", "tool", "1"), nil, 0o600))
				require.NoError(t, inst.PreserveInstalledIdentities(map[string][]string{name: {"1"}}))
				dir, err := inst.bindingDir(name)
				require.NoError(t, err)
				require.NoFileExists(t, filepath.Join(dir, bindingFilename("1")))
			case "preserve-exact":
				require.NoError(t, inst.writeInstalledIdentity(name, "1", "old/tool"))
				require.NoError(t, inst.PreserveInstalledIdentities(map[string][]string{name: {"1"}}))
				o, r, ok := inst.readInstalledIdentity(name, "1")
				require.True(t, ok)
				require.Equal(t, "old/tool", o+"/"+r)
			case "aqua-latest":
				inst.selectedSpec = "aqua:old/tool"
				inst.selectedCatalog = &schema.ToolchainRegistry{Name: "private", Type: "aqua"}
				inst.selectedID = "old/tool"
				require.NoError(t, inst.CreateLatestFile("old", "tool", "1"))
				reused, err := inst.ReuseInstalledTool(t.Context(), "old", "tool", "latest")
				require.NoError(t, err)
				require.True(t, reused)
				o, r, ok := inst.readInstalledIdentity(inst.selectedSpec, "1")
				require.True(t, ok)
				require.Equal(t, "old/tool", o+"/"+r)
				require.Nil(t, inst.InstalledLatestVersion(inst.selectedSpec))
			}
		})
	}
}

func TestSelectorWriteRetainsRepositoryLock(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "dev.toml"), []byte(`backends=["aqua:org/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{{Name: "team", Type: "mise", Source: root}}}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")))
	const spec = "mise:team/dev"
	bound, owner, repo, err := inst.BindToolSpec(spec, "latest")
	require.NoError(t, err)
	dir, err := bound.bindingDir(spec)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0o700))
	shared := filepath.Join(bound.GetToolDir(owner, repo), "latest")
	done := make(chan error, 1)
	require.NoError(t, filelock.New(dir+".latest.lock").WithExclusive(t.Context(), func() error {
		go func() { done <- bound.CreateLatestFile(owner, repo, "1") }()
		require.Eventually(t, func() bool { data, err := os.ReadFile(shared); return err == nil && string(data) == "1" }, 3*time.Second, 10*time.Millisecond)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		err := filelock.New(shared+".lock").WithShared(ctx, func() error { return nil })
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		return nil
	}))
	require.NoError(t, <-done)
}
