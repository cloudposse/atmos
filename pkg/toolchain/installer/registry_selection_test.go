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
	_ "github.com/cloudposse/atmos/pkg/toolchain/registry/atmos"
	"github.com/cloudposse/atmos/pkg/toolchain/verification"
)

func TestMisePinnedArtifact(t *testing.T) {
	var checksum atomic.Value
	checksum.Store("a8076d3d28d21e02012b20eaf7dbf75409a6277134439025f282e368e3305abf")
	asset := EnsureWindowsExeExtension("fixture")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/registry.yaml":
			fmt.Fprintf(w, `packages:
  - type: http
    repo_owner: fixtures
    repo_name: fixture
    url: %s/%s
    format: raw
    checksum:
      type: http
      url: %s/checksums.txt
      algorithm: sha256
`, base, asset, base)
		case "/" + asset:
			w.Write([]byte("#!/bin/sh\n"))
		case "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", checksum.Load(), asset)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base := server.URL
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(`backends=["aqua:fixtures/fixture"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Aliases: map[string]string{"chain": "qualified", "qualified": "aqua:fixtures/fixture", "short": "demo", "named": "mise:catalog/demo", "mise:catalog/demo": "cycle", "cycle": "cycle"}, Registries: []schema.ToolchainRegistry{
		{Name: "project", Type: "atmos", Priority: 200, Tools: map[string]any{"fixtures/fixture": map[string]any{"type": "http", "url": base + "/shadow"}}},
		{Name: "catalog", Type: "mise", Priority: 50, Source: dir},
		{Name: "mirror", Type: "aqua", Priority: 1, Source: base + "/registry.yaml"},
	}}}
	all, err := registry.LoadFromConfig(cfg)
	require.NoError(t, err)
	i := New(WithConfiguredRegistry(all), WithAtmosConfig(cfg), WithBinDir(t.TempDir()), WithCacheDir(t.TempDir()))
	shadow, err := i.FindTool("fixtures", "fixture", "1")
	require.NoError(t, err)
	require.Equal(t, base+"/shadow", shadow.URL)
	i.verificationPolicy = verification.Policy{Checksums: verification.PolicyRequired, Signatures: verification.PolicyDisabled}
	for _, name := range []string{"invalid/name/extra", "aqua:bad", "aqua:../tool", "cycle"} {
		_, _, _, err := i.BindToolSpec(name, "1.0.0")
		require.ErrorIs(t, err, ErrInvalidToolSpec)
	}
	for _, tc := range []struct{ name, registry string }{{"qualified", "mirror"}, {"short", "catalog"}, {"mise:demo", "catalog"}, {"named", "catalog"}, {"mise:catalog/demo", "catalog"}} {
		bound, o, r, err := i.BindToolSpec(tc.name, "1.0.0")
		require.NoError(t, err)
		tool, err := bound.FindTool(o, r, "1.0.0")
		require.NoError(t, err)
		source, backend := bound.BoundSource()
		require.Equal(t, "aqua:fixtures/fixture", backend)
		if tc.registry == "catalog" {
			require.Equal(t, tc.registry, source)
		}
		require.Equal(t, tc.registry, tool.Registry)
		require.Equal(t, "aqua:fixtures/fixture", tool.Backend)
		dest, err := bound.Install(o, r, "1.0.0")
		require.NoError(t, err)
		b, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, "#!/bin/sh\n", string(b))
	}
	checksum.Store("0000")
	bound, o, r, err := i.BindToolSpec("short", "2.0.0")
	require.NoError(t, err)
	_, err = bound.Install(o, r, "2.0.0")
	require.ErrorContains(t, err, "checksum")
}

func TestMiseDefaultDiscoveryCompatibility(t *testing.T) {
	previous := defaultRegistry
	t.Cleanup(func() { defaultRegistry = previous })
	finder := &testShortNameRegistry{owner: "legacy", repo: "jq"}
	defaultRegistry = func() registry.ToolRegistry { return finder }
	resolver := &DefaultToolResolver{}
	o, r, err := resolver.Resolve("jq")
	require.NoError(t, err)
	require.Equal(t, "legacy/jq", o+"/"+r)
	finder.err = registry.ErrToolNotFound
	o, r, err = resolver.Resolve("jq")
	require.NoError(t, err)
	require.Equal(t, "jqlang/jq", o+"/"+r)
	_, _, err = resolver.Resolve("bundler")
	require.ErrorContains(t, err, "gem:bundler")
}

func TestMiseInstalledIdentity(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(`backends=["aqua:real/demo"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Aliases: map[string]string{"short": "demo"}, Registries: []schema.ToolchainRegistry{
		{Name: "project", Type: "atmos", Priority: 51, Tools: map[string]any{"project/demo": map[string]any{}}},
		{Name: "catalog", Type: "mise", Source: dir, Priority: 50},
	}}}
	i := New(WithAtmosConfig(cfg))
	for _, tc := range []struct{ input, id string }{{"short", "project/demo"}, {"mise:demo", "real/demo"}, {"aqua:custom/demo", "custom/demo"}, {"custom/demo", "custom/demo"}} {
		o, r, err := i.ResolveInstalledIdentity(tc.input, "1")
		require.NoError(t, err)
		require.Equal(t, tc.id, o+"/"+r)
	}
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Type: "aqua", Source: "https://example.invalid/index.yaml", Priority: 100})
	_, _, err := i.ResolveInstalledIdentity("short", "1")
	require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
}

func TestMiseScopedLatest(t *testing.T) {
	i := &Installer{}
	bound, _, _, _, err := i.LatestTool("o", "r")
	require.Nil(t, bound)
	require.ErrorIs(t, err, registry.ErrRegistryNotRegistered)
	mirror := &verifierBootstrapRegistry{latest: "2.1.0"}
	i.configuredReg = mirror
	_, _, _, v, err := i.LatestTool("o", "r")
	require.NoError(t, err)
	require.Equal(t, "2.1.0", v)
	i.selectedBackend = mirror
	i.selectedSpec = "o/r"
	i.resolver = &DefaultToolResolver{}
	_, o, r, v, err := i.LatestTool("o", "r")
	require.NoError(t, err)
	require.Equal(t, "o/r@2.1.0", o+"/"+r+"@"+v)
	mirror.latestErr = registry.ErrNoVersionsFound
	bound, _, _, _, err = i.LatestTool("o", "r")
	require.Nil(t, bound)
	require.ErrorIs(t, err, registry.ErrNoVersionsFound)
}

func TestMiseBuiltinPriority(t *testing.T) {
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "kics.toml"), []byte(`backends=["aqua:custom/kics"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{{Name: "custom", Type: "mise", Priority: 50, Source: d}}}}
	inst := New(WithAtmosConfig(cfg))
	for _, tc := range []struct{ name, id string }{{"kics", "Checkmarx/kics"}, {"mise:kics", "custom/kics"}} {
		o, r, err := inst.ResolveInstalledIdentity(tc.name, "1")
		require.NoError(t, err)
		require.Equal(t, tc.id, o+"/"+r)
	}
	cfg.Toolchain.Registries[0].Priority = 150
	o, r, err := inst.ResolveInstalledIdentity("kics", "1")
	require.NoError(t, err)
	require.Equal(t, "custom/kics", o+"/"+r)
}

func TestMiseLatestMetadataOnlyFallback(t *testing.T) {
	for _, test := range []struct {
		name         string
		bound        bool
		failure      error
		wantFallback bool
	}{
		{"canonical inline recipe", false, registry.ErrVersionQueryUnsupported, true},
		{"qualified mirror", true, registry.ErrVersionQueryUnsupported, false},
		{"upstream with no releases", false, registry.ErrNoVersionsFound, false},
		{"unreachable upstream", false, registry.ErrHTTPRequest, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := &verifierBootstrapRegistry{latest: "1.11.4"}
			configured := &verifierBootstrapRegistry{latestErr: test.failure}
			inst := &Installer{configuredReg: configured, registryFactory: verifierBootstrapFactory{registry: upstream}}
			if test.bound {
				inst.selectedBackend = configured
			}
			_, _, _, version, err := inst.LatestTool("hashicorp", "terraform")
			if test.wantFallback {
				require.NoError(t, err)
				require.Equal(t, "1.11.4", version)
				require.Equal(t, 1, upstream.latestCalls)
			} else {
				require.ErrorIs(t, err, test.failure)
				require.Zero(t, upstream.latestCalls)
			}
		})
	}
}

func TestMiseLocatorWithInjectedResolver(t *testing.T) {
	t.Parallel()
	const locator = "mise:secondary/demo"
	inst := New(WithResolver(&mockToolResolver{mapping: map[string][2]string{locator: {"lower", "demo"}}}))
	owner, repo, err := inst.ParseToolSpecWithVersion(locator, "1")
	require.NoError(t, err)
	require.Equal(t, "lower/demo", owner+"/"+repo)
}
