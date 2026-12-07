package toolchain

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/lockfile"
	"github.com/stretchr/testify/require"
)

func TestLockSystemNativeFallback(t *testing.T) {
	setupTestIO(t)
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/artifact-1.7", r.URL.Path)
		_, _ = w.Write([]byte("fixture executable"))
	}))
	defer mirror.Close()
	cfg := &schema.AtmosConfiguration{BasePathAbsolute: root, Toolchain: schema.Toolchain{
		InstallPath: filepath.Join(root, "tools"), VersionsFile: filepath.Join(root, ".tool-versions"), UseLockFile: true, Aliases: map[string]string{"jq": "fixture/jq", "headers": "project/headers"},
		Registries: []schema.ToolchainRegistry{{Name: "project", Type: "atmos", Priority: 150, Tools: map[string]any{
			"fixture/jq":      map[string]any{"type": "http", "url": mirror.URL + "/artifact-{{.Version}}", "format": "raw"},
			"project/headers": map[string]any{"type": "system", "managers": map[string]any{"apt": "libssl-dev"}},
		}}},
	}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("system:jq 1.7\nheaders present\n"), 0o600))
	opts := LockOptions{MaxConcurrency: 2}
	require.NoError(t, RunLock(nil, opts))
	require.NoError(t, RunLock([]string{"system:jq"}, opts))
	require.ErrorContains(t, RunLock([]string{"headers"}, opts), "no lockable native fallback")
	f, err := lockfile.Load(filepath.Join(cfg.Toolchain.InstallPath, "toolchain.lock.yaml"))
	require.NoError(t, err)
	platform := runtime.GOOS + "_" + runtime.GOARCH
	require.NotEmpty(t, f.Tools["fixture/jq"].Versions["1.7"].Platforms[platform].Checksum)
	require.NotContains(t, f.Tools, "project/headers")
	cfg.Toolchain.FrozenLockFile = true
	selected, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
	require.NoError(t, err)
	require.Equal(t, "atmos", selected.Manager)
	require.False(t, selected.Ready)
}
