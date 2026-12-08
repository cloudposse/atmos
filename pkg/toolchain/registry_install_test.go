package toolchain

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/lockfile"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/registry/aqua"
	"github.com/stretchr/testify/require"
)

func TestMiseConfigScopedAutomaticBatch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tool.toml"), []byte(`backends=[{full="aqua:older/tool",max_version="2.0.0"},"aqua:newer/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: t.TempDir(), Registries: []schema.ToolchainRegistry{{Name: "local", Type: "mise", Source: dir}}}}
	inst := NewInstallerForConfig(cfg)
	for _, x := range []struct{ o, v string }{{"older", "1.9.0"}, {"newer", "2.0.0"}} {
		dest := inst.GetBinaryPath(x.o, "tool", x.v, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o700))
		require.NoError(t, os.WriteFile(dest, []byte("fixture"), 0o700))
	}
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0", "mise:tool@2.0.0"}, false))
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:missing@1.9.0"}, false))
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"tool@"}, false))
	cfg.Toolchain.FrozenLockFile = true
	require.Error(t, RunAutomaticInstallBatchForConfig(cfg, []string{"mise:tool@1.9.0"}, false))
}

func TestLockMiseLatestRebindsArtifact(t *testing.T) {
	setupTestIO(t)
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL", server.URL)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", server.URL)
	// The bound catalog uses tags, while a direct public Aqua lookup sees releases.
	registry.RegisterDefaultRegistry(func() registry.ToolRegistry {
		return aqua.NewAquaRegistry(aqua.WithRegistryBaseURL(server.URL + "/catalog"))
	})
	t.Cleanup(func() { registry.RegisterDefaultRegistry(NewAquaRegistry) })
	for _, owner := range []string{"newer", "older"} {
		mux.HandleFunc("/catalog/pkgs/"+owner+"/tool/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "packages:\n  - type: http\n    repo_owner: %s\n    repo_name: tool\n    version_source: github_tag\n    url: %s/%s-asset\n    format: raw\n", owner, server.URL, owner)
		})
	}
	mux.HandleFunc("/repos/newer/tool/releases", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"tag_name":"3.0.0"}]`) })
	mux.HandleFunc("/repos/newer/tool/tags", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[{"name":"1.9.0"}]`) })
	mux.HandleFunc("/pkgs/newer/tool/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "packages:\n  - type: github_release\n    repo_owner: newer\n    repo_name: tool\n")
	})
	upstream, err := NewAquaRegistry().GetLatestVersion("newer", "tool")
	require.NoError(t, err)
	require.Equal(t, "3.0.0", upstream)
	mux.HandleFunc("/older-asset", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "verified artifact") })
	require.NoError(t, os.WriteFile(filepath.Join(root, "tool.toml"), []byte(`backends=[{full="aqua:older/tool",max_version="2.0.0"},"aqua:newer/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions"), Registries: []schema.ToolchainRegistry{{Name: "catalog", Type: "mise", Source: root}}}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mise:tool latest\n"), 0o600))
	require.NoError(t, RunLock([]string{"mise:tool"}, LockOptions{MaxConcurrency: 1}))
	f, err := lockfile.Load(filepath.Join(root, "toolchain.lock.yaml"))
	require.NoError(t, err)
	require.NotContains(t, f.Tools, "newer/tool")
	require.Contains(t, f.Tools, "older/tool")
	entry := f.Tools["older/tool"].Versions["1.9.0"].Platforms[runtime.GOOS+"_"+runtime.GOARCH]
	require.NotEmpty(t, entry.Checksum)
	require.Equal(t, server.URL+"/older-asset", entry.URL)
	pinned := lockOneTool(toolInfo{name: "mise:tool", owner: "newer", repo: "tool", version: "1.9.0"})
	require.Equal(t, lockResultLocked, pinned.result)
	require.Equal(t, "older/tool@1.9.0 locked", pinned.message)

	// A mirror that cannot answer latest must keep its diagnostic, even though upstream has a release.
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "mirror", Type: "aqua", Source: server.URL + "/mirror.yaml"})
	outcome := lockOneTool(toolInfo{name: "mise:tool", owner: "newer", repo: "tool", version: "latest"})
	require.Equal(t, lockResultFailed, outcome.result)
	require.Contains(t, outcome.message, "version queries")
}
