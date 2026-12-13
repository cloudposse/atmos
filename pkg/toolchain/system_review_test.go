package toolchain

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

func TestSystemReviewConcreteBackend(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{managerAtmos}
	reg := filepath.Join(root, "catalog")
	require.NoError(t, os.Mkdir(reg, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(reg, "tool.toml"), []byte(`backends=[{full="aqua:first/tool",min_version="1",max_version="2"},"aqua:second/tool"]`), 0o600))
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "bounds", Type: "mise", Source: reg})
	cfg.Toolchain.Registries[0].Tools["project/tool"] = map[string]any{"type": "system", "managers": map[string]any{managerAtmos: "mise:tool"}}
	inst := NewInstallerForConfig(cfg)
	write := func(owner, version string) string {
		p := inst.GetBinaryPath(owner, "tool", version, "tool")
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, nil, 0o700))
		return p
	}
	write("second", "1.2")
	_, err := ResolveInstalledSystem(t.Context(), cfg, "project/tool", ">=1 <2")
	require.ErrorIs(t, err, errSystemUnavailable)
	// The fallback's published 1.9 is in the dependency range but belongs
	// to the first recipe at that version. Only the first recipe publishes 1.6.
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "packages:\n- {type: github_release, repo_owner: first, repo_name: tool}\n- {type: github_release, repo_owner: second, repo_name: tool}\n")
	}))
	defer mirror.Close()
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "mirror", Type: "aqua", Source: mirror.URL + "/registry.yaml"})
	api := NewMockGitHubAPI()
	api.SetReleases("first", "tool", []string{"1.6"})
	api.SetReleases("second", "tool", []string{"1.9", "2.2"})
	SetGitHubAPI(api)
	t.Cleanup(ResetGitHubAPI)
	pending, err := ResolveSystem(t.Context(), cfg, "project/tool", ">=1 <2", true)
	require.NoError(t, err)
	require.False(t, pending.Ready)
	require.Equal(t, "first/tool", pending.Package)
	require.Equal(t, "1.6", pending.Pin)
	first := write("first", "1.1")
	second := write("second", "2.2")
	for _, tc := range []struct{ request, path string }{{">=1 <2", first}, {"1.1", first}, {">=1 <3", second}, {"2.2", second}} {
		s, err := ResolveInstalledSystem(t.Context(), cfg, "project/tool", tc.request)
		require.NoError(t, err)
		require.Equal(t, tc.path, s.Binary)
	}
}

func TestSystemReviewManifestEffectivePin(t *testing.T) {
	cfg, root := packageFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq.ready"), nil, 0o600))
	const manifest = "system:jq 1.7\n"
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte(manifest), 0o600))
	opts := PackageOptions{OnlyPackages: true, Action: "install"}
	_, err := RunPackageRequests(t.Context(), []string{"data"}, opts)
	require.NoError(t, err)
	_, err = RunPackageRequests(t.Context(), []string{"data@present"}, opts)
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	contents, err := os.ReadFile(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	require.Equal(t, manifest, string(contents))
	_, err = RunPackageRequests(t.Context(), []string{"system:jq", "system:jq@1.7"}, opts)
	require.NoError(t, err)
	require.NoFileExists(t, filepath.Join(root, "invocations"))
}

func TestSystemAliasManifestPin(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq.ready"), nil, 0o600))
	for _, tc := range []struct{ declared, alternate string }{
		{"system:jq", "data"}, {"data", "system:jq"},
	} {
		t.Run(tc.declared, func(t *testing.T) {
			const pinned = "1.8"
			manifest := tc.declared + " " + pinned + "\n"
			require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte(manifest), 0o600))
			s, err := ResolveInstalledSystem(t.Context(), cfg, tc.alternate, "")
			require.ErrorIs(t, err, errSystemUnavailable)
			require.Equal(t, pinned, s.Request)
			s, err = ResolveSystem(t.Context(), cfg, tc.alternate, "", true)
			require.ErrorIs(t, err, errSystemUnavailable)
			require.Equal(t, pinned, s.Request)
			s, err = ResolveInstalledSystem(t.Context(), cfg, tc.alternate, "1.7")
			require.NoError(t, err)
			require.True(t, s.Ready)

			require.NoError(t, AddToolVersion(tc.alternate, pinned, false))
			require.ErrorIs(t, AddToolVersion(tc.alternate, packagePresent, false), ErrInvalidToolSpec)
			contents, err := os.ReadFile(cfg.Toolchain.VersionsFile)
			require.NoError(t, err)
			require.Equal(t, manifest, string(contents))
			require.NoError(t, AddToolVersion(tc.alternate, "1.7", true))
			m, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
			require.NoError(t, err)
			require.Equal(t, map[string][]string{tc.declared: {"1.7"}}, m.Tools)
		})
	}
}

func TestSystemAliasConcurrentWrites(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	file := filepath.Join(t.TempDir(), ".tool-versions")
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: file, Aliases: map[string]string{"query": "system:yq"}}}
	previous := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(previous) })
	start := make(chan struct{})
	results := make(chan error, 2)
	for name, version := range map[string]string{"system:yq": "1.0", "query": "2.0"} {
		go func() {
			<-start
			results <- AddToolToVersions(file, name, version)
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first == nil {
		require.ErrorIs(t, second, ErrInvalidToolSpec)
	} else {
		require.ErrorIs(t, first, ErrInvalidToolSpec)
		require.NoError(t, second)
	}
	manifest, err := LoadToolVersions(file)
	require.NoError(t, err)
	require.Len(t, manifest.Tools, 1)
}

func TestSystemAliasLegacyManifest(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Aliases["broken"] = "broken"
	// Equivalent declarations can occur in manifests written before alias-aware adds.
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("system:jq 1.7\ndata 1.8\nbroken 1.0\n"), 0o600))
	_, err := ResolveInstalledSystem(t.Context(), cfg, "data", "")
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	require.NoError(t, AddToolVersion("data", "1.8", true))
	m, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	require.Equal(t, []string{"1.8"}, m.Tools["data"])
	require.Equal(t, []string{"1.8"}, m.Tools["system:jq"])
	require.Equal(t, []string{"1.0"}, m.Tools["broken"])
}

func TestSystemAliasDistinctRecipesWithSameBasename(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Registries[0].Tools["other/headers"] = map[string]any{"type": "system", "managers": map[string]any{"brew": "gnutls"}}
	require.NoError(t, AddToolVersion("other/headers", "3.0", false))
	m, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	require.Equal(t, []string{packagePresent}, m.Tools["headers"])
	require.Equal(t, []string{"3.0"}, m.Tools["other/headers"])
	_, err = RunPackageRequests(t.Context(), nil, PackageOptions{OnlyPackages: true, Action: packageStatus})
	require.NoError(t, err)
}

func TestSystemReviewNixProfileSurvivesFailedCurrentEval(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"nix"}
	profile := nixProfile(cfg)
	require.NoError(t, os.MkdirAll(profile, 0o700))
	bin := filepath.Join(root, "hash-jq-1.7", "bin", "jq")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	require.NoError(t, os.WriteFile(bin, nil, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nix"), []byte(`#!/bin/sh
case "$1" in
eval)
 case "$*" in *--offline*) ;; *) if [ "$REQUIRE_OFFLINE" = 1 ]; then echo 'unexpected online eval' >&2; exit 2; fi;; esac
 for last;do :;done
 case "$last" in locked*) echo 1.7;; *) echo 'current source unreachable' >&2;exit 1;; esac;;
profile) printf '{"elements":{"jq":{"active":true,"url":"locked","originalUrl":"flake:nixpkgs","attrPath":"packages.system.jq","storePaths":["%s/hash-jq-1.7"]}}}\n' "$ROOT";;
esac`), 0o700))
	t.Setenv("REQUIRE_OFFLINE", "1")
	for _, installedOnly := range []bool{true, false} {
		var s *SystemSelection
		var err error
		if installedOnly {
			s, err = ResolveInstalledSystem(t.Context(), cfg, "system:jq", "1.7")
		} else {
			s, err = ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
		}
		require.NoError(t, err)
		require.True(t, s.Ready)
		require.Equal(t, bin, s.Binary)
		require.Contains(t, strings.Join(s.Reasons, " "), "current source unreachable")
	}
	t.Setenv("REQUIRE_OFFLINE", "0")
	_, err := ResolveSystem(t.Context(), cfg, "system:jq", "2.0", true)
	require.ErrorContains(t, err, "current source unreachable")
}

func TestSystemReviewApkInstalledWithPolicyWarning(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"apk"}
	require.NoError(t, os.WriteFile(filepath.Join(root, "apk"), []byte(`#!/bin/sh
echo 'WARNING: repository temporarily unavailable' >&2
case "$1" in
policy) printf 'jq policy:\n  1.7-r0:\n    lib/apk/db/installed\n';;
info) echo 'jq-1.7-r0 contains:'; echo 'usr/include/jq.h';;
esac`), 0o700))
	s, err := ResolveInstalledSystem(t.Context(), cfg, "system:jq", "present")
	require.NoError(t, err)
	require.True(t, s.Ready)
	require.Empty(t, s.Binary)
	require.Equal(t, "1.7-r0", s.Installed)
}

func TestSystemReviewExplicitBundleEntrypoint(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Prefer = []string{managerAtmos}
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for _, name := range []string{"node", "npm"} {
		entry, err := w.Create("bin/" + name)
		require.NoError(t, err)
		_, err = io.WriteString(entry, "fixture")
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive.Bytes()) }))
	defer server.Close()
	tools := cfg.Toolchain.Registries[0].Tools
	tools["project/npm"] = map[string]any{"type": "system", "binary_name": "npm", "managers": map[string]any{managerAtmos: "vendor/node"}}
	tools["project/runtime"] = map[string]any{"type": "system", "managers": map[string]any{managerAtmos: "vendor/node"}}
	tools["vendor/node"] = map[string]any{"type": "http", "url": server.URL + "/node.zip", "format": "zip", "files": []any{map[string]any{"name": "node", "src": "bin/node"}, map[string]any{"name": "npm", "src": "bin/npm"}}}
	s, err := ResolveSystem(t.Context(), cfg, "project/npm", "1", false)
	require.NoError(t, err)
	require.False(t, s.Ready)
	bin, err := EnsureSystemDependency(cfg, s, true)
	require.NoError(t, err)
	require.Equal(t, "npm", filepath.Base(bin))
	for _, tc := range []struct{ name, binary string }{{"project/npm", "npm"}, {"project/runtime", "node"}} {
		s, err := ResolveInstalledSystem(t.Context(), cfg, tc.name, "1")
		require.NoError(t, err)
		require.True(t, s.Ready)
		require.Equal(t, tc.binary, filepath.Base(s.Binary))
	}
	tools["project/invalid"] = map[string]any{"type": "system", "binary_name": "../other", "managers": map[string]any{managerAtmos: "vendor/node"}}
	_, err = ResolveInstalledSystem(t.Context(), cfg, "project/invalid", "1")
	require.ErrorIs(t, err, ErrInvalidToolSpec)
}

type recordingAliasResolver struct {
	lookups []string
}

func (r *recordingAliasResolver) Resolve(name string) (string, string, error) {
	r.lookups = append(r.lookups, name)
	return "vendor", "widget", nil
}

func TestFullNameDuplicateLookupChecksOnlyMatchingVersions(t *testing.T) {
	manifest := &ToolVersions{Tools: map[string][]string{"system:jq": {"1.7"}, "headers": {"present"}}}
	resolver := &recordingAliasResolver{}
	require.Empty(t, fullNameConflictsWithAlias(manifest, "vendor/widget", "1.0", resolver))
	require.Empty(t, resolver.lookups)
	manifest.Tools["system:jq"] = append(manifest.Tools["system:jq"], "1.0")
	require.Equal(t, "system:jq", fullNameConflictsWithAlias(manifest, "vendor/widget", "1.0", resolver))
	require.Equal(t, []string{"system:jq"}, resolver.lookups)
}

func TestColdNixProfileResolution(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"nix", "brew"}
	require.NoError(t, os.MkdirAll(nixProfile(cfg), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "nix"), []byte(`#!/bin/sh
case "$1" in
profile) echo '{"elements":{"jq":{"active":true,"url":"locked","originalUrl":"flake:nixpkgs","attrPath":"packages.system.jq","storePaths":["/nix/store/fixture-jq-1.7"]}}}';;
eval)
  case "$*" in *--offline*) echo "locked flake missing from cache" >&2; exit 1;; esac
  echo "$*" >> "$ROOT/online"
  echo 1.7;;
esac`), 0o700))
	_, err := ResolveInstalledSystem(t.Context(), cfg, "system:jq", "1.7")
	require.ErrorIs(t, err, errSystemUnavailable)
	require.NoFileExists(t, filepath.Join(root, "online"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq.ready"), nil, 0o600))
	found, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
	require.NoError(t, err)
	require.Equal(t, "brew", found.Manager)
	require.NoFileExists(t, filepath.Join(root, "online"))
	require.NoError(t, os.Remove(filepath.Join(root, "jq.ready")))
	found, err = ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
	require.NoError(t, err)
	require.Equal(t, "nix", found.Manager)
	require.True(t, found.Ready)
	require.FileExists(t, filepath.Join(root, "online"))
}

func TestUnsatisfiedHostInstallSuggestsAvailableVersions(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	_, err := ResolveSystem(t.Context(), cfg, "system:jq", "99", true)
	require.ErrorContains(t, err, "atmos toolchain get system:jq --all")
	require.NotContains(t, err.Error(), "run atmos toolchain packages install")
}

func TestMixedPartialInstallRecordsSuccessfulNative(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{managerAtmos}
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("# retained\ndemo/fresh 2\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "localcmd"), nil, 0o700))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "failed") {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "good")
	}))
	defer server.Close()
	for _, name := range []string{"fresh", "cached", "failed"} {
		cfg.Toolchain.Registries[0].Tools["demo/"+name] = map[string]any{"type": "http", "format": "raw", "url": server.URL + "/" + name}
	}
	inst := NewInstallerForConfig(cfg)
	_, err := inst.Install("demo", "cached", "1")
	require.NoError(t, err)
	handled, err := RunPackageRequests(t.Context(), []string{"localcmd@system", "demo/fresh@2", "demo/cached@1", "system:demo/cached@1", "system:demo/failed@1", "demo/fresh@1", "system:demo/fresh"}, PackageOptions{Action: "install", AsDefault: true, MaxConcurrency: 3})
	require.True(t, handled)
	require.ErrorContains(t, err, "demo/failed")
	manifest, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	// --default replaces the declaration. The last successful argument wins
	// regardless of the order in which its workers finished.
	require.Equal(t, []string{"1"}, manifest.Tools["demo/fresh"])
	_, err = inst.FindBinaryPath("demo", "fresh", "2")
	require.NoError(t, err)
	require.Equal(t, []string{"1"}, manifest.Tools["demo/cached"])
	require.Equal(t, []string{"1"}, manifest.Tools["system:demo/cached"])
	require.Equal(t, []string{"present"}, manifest.Tools["system:demo/fresh"])
	require.NotContains(t, manifest.Tools, "system:demo/failed")
	require.NotContains(t, manifest.Tools, "demo/failed")
}

func TestInstalledCatalogBindingsSurviveClean(t *testing.T) {
	for _, shared := range []bool{true, false} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("ATMOS_XDG_CACHE_HOME", root)
			cfg := &schema.AtmosConfiguration{BasePathAbsolute: root, Toolchain: schema.Toolchain{VersionsFile: filepath.Join(root, ".tool-versions")}}
			previous := GetAtmosConfig()
			SetAtmosConfig(cfg)
			t.Cleanup(func() { SetAtmosConfig(previous) })
			cache := filepath.Join(root, "atmos", "toolchain")
			mise := filepath.Join(root, "atmos", "mise-registries")
			if shared {
				cfg.Toolchain.InstallPath = cache
			} else {
				cfg.Toolchain.InstallPath = filepath.Join(root, "install")
			}
			cfg.Toolchain.Install = schema.ToolchainInstallNever
			mapping := []byte(`backends=["aqua:vendor/bundle"]`)
			var archive bytes.Buffer
			compress := gzip.NewWriter(&archive)
			tarball := tar.NewWriter(compress)
			require.NoError(t, tarball.WriteHeader(&tar.Header{Name: "src/registry/dev.toml", Mode: 0o600, Size: int64(len(mapping))}))
			_, err := tarball.Write(mapping)
			require.NoError(t, err)
			require.NoError(t, tarball.Close())
			require.NoError(t, compress.Close())
			var offline atomic.Bool
			var offlineRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if offline.Load() {
					offlineRequests.Add(1)
					http.Error(w, "catalog unavailable", http.StatusServiceUnavailable)
					return
				}
				switch r.URL.Path {
				case "/archive":
					_, _ = w.Write(archive.Bytes())
				case "/source.yaml":
					fmt.Fprintf(w, "packages:\n- type: http\n  repo_owner: vendor\n  repo_name: bundle\n  binary_name: mytool\n  format: raw\n  url: http://%s/mytool\n", r.Host)
				default:
					_, _ = io.WriteString(w, "installed")
				}
			}))
			defer server.Close()
			cfg.Toolchain.Registries = []schema.ToolchainRegistry{
				{Name: "team", Type: "mise", Source: server.URL + "/archive", Priority: 50},
				{Name: "mirror", Type: "aqua", Source: server.URL + "/source.yaml", Priority: 30},
			}
			require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mytool 1.0\nmise:team/dev 2.0\n"), 0o600))
			tools, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
			require.NoError(t, err)
			inst := NewInstallerForConfig(cfg)
			for name, pins := range tools.Tools {
				bound, o, r, err := inst.BindToolSpec(name, pins[0])
				require.NoError(t, err)
				_, err = bound.Install(o, r, pins[0])
				require.NoError(t, err)
			}
			if !shared {
				// A second selector for the same ready binary only enters through the cache-hit path.
				state, err := installOrSkipTool(inst, toolInfo{name: "mise:dev", version: "2.0"}, false, false)
				require.NoError(t, err)
				require.Equal(t, resultSkipped, state)
			}
			if shared {
				// Simulate older installations for which only the disposable catalogs exist.
				require.NoError(t, os.RemoveAll(filepath.Join(cfg.Toolchain.InstallPath, "installed-bindings")))
			}
			offline.Store(true)
			require.NoError(t, RunClean(cfg.Toolchain.InstallPath, cache, filepath.Join(root, "temp"), CleanOptions{CacheOnly: true, Force: true, MiseCacheDir: mise}))
			entries, err := filepath.Glob(filepath.Join(mise, "*.tar.gz"))
			require.NoError(t, err)
			require.Empty(t, entries)
			entries, err = filepath.Glob(filepath.Join(cache, "aqua-identities", "*.json"))
			require.NoError(t, err)
			require.Empty(t, entries)
			fresh := NewInstallerForConfig(cfg)
			for name, pins := range tools.Tools {
				o, r, err := fresh.ResolveInstalledIdentity(name, pins[0])
				require.NoError(t, err)
				require.Equal(t, "vendor/bundle", o+"/"+r)
				_, err = fresh.FindBinaryPath(o, r, pins[0])
				require.NoError(t, err)
				candidates, err := fresh.ToolCandidates(name, true)
				require.NoError(t, err)
				require.Len(t, candidates, 1)
				require.True(t, candidates[0].AcceptsVersion(pins[0]))
				require.False(t, candidates[0].AcceptsVersion("unrelated"))
			}
			_, paths, err := buildPathEntriesWithLocator(tools, fresh, false)
			require.NoError(t, err)
			require.Len(t, paths, 2)
			if !shared {
				o, r, err := fresh.ResolveInstalledIdentity("mise:dev", "2.0")
				require.NoError(t, err)
				require.Equal(t, "vendor/bundle", o+"/"+r)
			}
			cfg.Toolchain.Registries[0].Source += "-changed"
			_, _, err = fresh.ResolveInstalledIdentity("mise:team/dev", "2.0")
			require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
			require.Zero(t, offlineRequests.Load())
		})
	}
}
