package installer

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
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
