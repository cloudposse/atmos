package toolchain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/registry/aqua"
	"github.com/stretchr/testify/require"
)

func TestSystemInspectionMixedManifest(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Aliases["portable"] = "system:org/portable"
	cfg.Toolchain.Registries[0].Tools["org/portable"] = map[string]any{"type": "http", "url": "https://example.invalid/portable", "version_prefix": "portable-"}
	const manifest = "headers present\nsystem:jq 1.7\nportable 1.8\n"
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte(manifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "openssl@3.ready"), nil, 0o600))
	binary := NewInstaller().GetBinaryPath("org", "portable", "1.8", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(binary), 0o700))
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\nexit 0"), 0o700))
	out := captureDataOutput(t)
	require.NoError(t, RunListWithOptions("json", true, false))
	var list ListToolsOutput
	require.NoError(t, json.Unmarshal(out.Bytes(), &list))
	require.Len(t, list.Tools, 2)
	for _, row := range list.Tools {
		require.True(t, row.Installed)
		require.Empty(t, row.InstallDate)
	}
	out.Reset()
	require.NoError(t, RunListWithOptions("plain", false, true))
	require.Equal(t, "system:jq@1.7\n", out.String())
	out.Reset()
	require.NoError(t, InfoExec("portable", "json"))
	var info SystemSelection
	require.NoError(t, json.Unmarshal(out.Bytes(), &info))
	require.Equal(t, binary, info.Binary)
	require.Equal(t, "1.8", info.Pin)
	require.Equal(t, "atmos", info.Manager)
	require.NotEmpty(t, info.Reasons)
	out.Reset()
	require.NoError(t, WhichExec("portable"))
	require.Equal(t, binary+"\n", out.String())
	require.ErrorContains(t, WhichExec("headers"), "no executable")
	out.Reset()
	require.NoError(t, ListToolVersions(false, 0, "headers", "json"))
	var pin ToolVersionInfo
	require.NoError(t, json.Unmarshal(out.Bytes(), &pin))
	require.Equal(t, ToolVersionInfo{Tool: "headers", Version: "present", Installed: true, Source: "brew"}, pin)
	releases := NewMockGitHubAPI()
	releases.SetReleases("org", "portable", []string{"portable-2.0", "portable-1.8"})
	SetGitHubAPI(releases)
	t.Cleanup(ResetGitHubAPI)
	out.Reset()
	require.NoError(t, ListToolVersions(true, 10, "", "json"))
	var versions []ToolVersionList
	require.NoError(t, json.Unmarshal(out.Bytes(), &versions))
	require.Len(t, versions, 3)
	require.Equal(t, "current candidate only", versions[0].Enumeration)
	require.Equal(t, "atmos", versions[1].Source)
	require.Equal(t, ToolVersionListEntry{Version: "1.8", Default: true, Installed: true}, versions[1].Versions[1])
	releases.SetError("org", "portable", errors.New("catalog unavailable"))
	require.ErrorContains(t, ListToolVersions(true, 1, "portable", "json"), "catalog unavailable")
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, AddToolVersion("headers", "9.0", true))
	out.Reset()
	require.NoError(t, ListToolVersions(true, 1, "headers", "json"))
	var candidates ToolVersionList
	require.NoError(t, json.Unmarshal(out.Bytes(), &candidates))
	require.Equal(t, "9.0", candidates.DefaultVersion)
	require.Equal(t, "brew", candidates.Source)
	require.Equal(t, []ToolVersionListEntry{{Version: "1.7", Installed: true}}, candidates.Versions)
	require.NoError(t, os.Remove(filepath.Join(root, "brew")))
	out.Reset()
	require.NoError(t, ListToolVersions(true, 0, "headers", "json"))
	candidates = ToolVersionList{}
	require.NoError(t, json.Unmarshal(out.Bytes(), &candidates))
	require.Equal(t, "no provider available", candidates.Enumeration)
	require.Empty(t, candidates.Versions)
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("headers present 9.0\n"), 0o600))
	require.ErrorContains(t, RunListWithOptions("json", false, false), "one version")
	require.ErrorContains(t, AddToolVersion("headers", "present", false), "--default")
}

func TestSystemGetHostInstalledVersion(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	const brew = `#!/bin/sh
case "$1" in
info) printf '{"formulae":[{"versions":{"stable":"%s"},"installed":[{"version":"1.7"}]}]}' "$CANDIDATE";;
--prefix) echo "$ROOT/1.7";;
*) exit 1;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "brew"), []byte(brew), 0o700))
	out := captureDataOutput(t)
	installed := ToolVersionListEntry{Version: "1.7", Installed: true}
	current := ToolVersionListEntry{Version: "1.8"}
	pinned := ToolVersionListEntry{Version: "1.7", Default: true, Installed: true}
	for _, tc := range []struct {
		name, request, candidate string
		limit                    int
		satisfied                bool
		want                     []ToolVersionListEntry
	}{
		{"pinned", "1.7", "1.8", 0, true, []ToolVersionListEntry{pinned, current}},
		{"limited", "1.7", "1.8", 1, true, []ToolVersionListEntry{pinned}},
		{"presence", "present", "1.8", 0, true, []ToolVersionListEntry{installed, current}},
		{"unsatisfied", "1.9", "1.8", 0, false, []ToolVersionListEntry{installed, current}},
		{"same candidate", "1.7", "1.7", 0, true, []ToolVersionListEntry{pinned}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CANDIDATE", tc.candidate)
			require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("headers "+tc.request+"\n"), 0o600))
			out.Reset()
			require.NoError(t, ListToolVersions(false, 0, "headers", "json"))
			var pin ToolVersionInfo
			require.NoError(t, json.Unmarshal(out.Bytes(), &pin))
			require.Equal(t, ToolVersionInfo{Tool: "headers", Source: "brew", Version: tc.request, Installed: tc.satisfied}, pin)
			out.Reset()
			require.NoError(t, ListToolVersions(true, tc.limit, "headers", "json"))
			var list ToolVersionList
			require.NoError(t, json.Unmarshal(out.Bytes(), &list))
			require.Equal(t, ToolVersionList{Tool: "headers", Source: "brew", DefaultVersion: tc.request, Enumeration: "current candidate only", Versions: tc.want}, list)
		})
	}
}

func TestNativeInfoEffectiveVersion(t *testing.T) {
	setupAddCommandRegistry(t)
	file := createTempToolVersionsFile(t, "infra 1.2\n")
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: file, InstallPath: t.TempDir(), Aliases: map[string]string{"infra": "aqua:hashicorp/terraform"}}}
	SetAtmosConfig(cfg)
	out := captureDataOutput(t)
	for _, spec := range []string{"infra", "infra@1.3"} {
		out.Reset()
		require.NoError(t, InfoExec(spec, "json"))
		var result map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &result))
		require.Equal(t, "hashicorp", result["owner"])
		require.Equal(t, "aqua:hashicorp/terraform", result["backend"])
		expected := "1.2"
		if spec == "infra@1.3" {
			expected = "1.3"
		}
		require.Equal(t, expected, result["selected_version"])
	}
	require.Error(t, InfoExec("infra@", "json"))
	mock := NewMockGitHubAPI()
	mock.SetReleases("hashicorp", "terraform", []string{"1.3", "1.2"})
	SetGitHubAPI(mock)
	t.Cleanup(ResetGitHubAPI)
	for _, name := range []string{"infra", ""} {
		out.Reset()
		require.NoError(t, ListToolVersions(false, 1, name, "json"))
		require.Contains(t, out.String(), "aqua:hashicorp/terraform")
		out.Reset()
		require.NoError(t, ListToolVersions(true, 2, name, "json"))
		require.Contains(t, out.String(), "1.3")
		require.NoError(t, ListToolVersions(true, 2, name, "table"))
	}
}

func TestInspectionProviderErrors(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"invalid"}
	for _, name := range []string{"", "headers"} {
		require.ErrorContains(t, ListToolVersions(true, 1, name, "json"), "unknown")
	}
	require.ErrorContains(t, InfoExec("headers", "json"), "unknown")
	require.ErrorContains(t, RunListWithOptions("plain", false, true), "unknown")
}

func TestPendingHostReusesInstalledNativeAcrossViews(t *testing.T) {
	packageFixture(t)
	path := NewInstaller().GetBinaryPath("jqlang", "jq", "1.7", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nexit 0"), 0o700))
	out := captureDataOutput(t)
	require.NoError(t, RunListWithOptions("plain", true, false))
	require.Equal(t, "system:jq@1.7\n", out.String())
	out.Reset()
	_, err := RunPackageRequests(t.Context(), nil, PackageOptions{OnlyPackages: true, Action: "status"})
	require.NoError(t, err)
	require.Contains(t, out.String(), "atmos:jqlang/jq")
	require.Contains(t, out.String(), "installed")
	out.Reset()
	require.NoError(t, WhichExec("system:jq"))
	require.Equal(t, path+"\n", out.String())
}

func TestMiseInspectionHonorsNamedRecipe(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"atmos"}
	require.NoError(t, os.WriteFile(filepath.Join(root, "demo.toml"), []byte(`backends=["aqua:fixture/demo"]`), 0o600))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/repos/fixture/demo/tags" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `[{"name":"other-9.0"},{"name":"demo-2.0"},{"name":"demo-1.0"}]`)
	}))
	t.Cleanup(api.Close)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", api.URL+"/api/v3")
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `packages:
  - type: http
    repo_owner: fixture
    repo_name: demo
    url: https://example.invalid/demo
    version_source: github_tag
    version_prefix: demo-
  - type: http
    repo_owner: fixture
    repo_name: unknown
    url: https://example.invalid/unknown
    version_source: unknown_feed
`)
	}))
	t.Cleanup(mirror.Close)
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{
		{Name: "catalog", Type: "mise", Source: root, Priority: 50},
		{Name: "mirror", Type: "aqua", Source: mirror.URL + "/registry.yaml", Priority: 10},
	}
	cfg.Toolchain.Aliases["tool"] = "system:mise:demo"
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("tool 1.0\nmise:demo 2.0\nfixture/demo 3.0\n"), 0o600))
	out := captureDataOutput(t)
	require.NoError(t, InfoExec("tool", "json"))
	var info SystemSelection
	require.NoError(t, json.Unmarshal(out.Bytes(), &info))
	require.Equal(t, "catalog", info.Registry)
	require.Equal(t, "aqua:fixture/demo", info.Backend)
	require.Equal(t, "1.0", info.Pin)
	require.NoError(t, InfoExec("tool", "table"))
	out.Reset()
	require.NoError(t, ListToolVersions(true, 1, "tool", "json"))
	var tags ToolVersionList
	require.NoError(t, json.Unmarshal(out.Bytes(), &tags))
	require.Equal(t, []ToolVersionListEntry{{Version: "2.0"}}, tags.Versions)
	out.Reset()
	require.NoError(t, ListToolVersions(true, 0, "mise:demo", "json"))
	require.NoError(t, json.Unmarshal(out.Bytes(), &tags))
	require.Len(t, tags.Versions, 2)
	require.Equal(t, "1.0", tags.Versions[0].Version)
	require.Equal(t, ToolVersionListEntry{Version: "2.0", Default: true}, tags.Versions[1])
	cfg.Toolchain.Aliases["unknown"] = "system:aqua:fixture/unknown"
	require.NoError(t, AddToolVersion("unknown", "1.0", false))
	out.Reset()
	require.NoError(t, ListToolVersions(true, 1, "unknown", "json"))
	require.Contains(t, out.String(), "version enumeration unavailable for unknown_feed")
	require.ErrorContains(t, ListToolVersions(true, 1, "aqua:fixture/unknown", "json"), "version enumeration unavailable for unknown_feed")
	out.Reset()
	require.NoError(t, ListToolVersions(false, 1, "mise:demo", "json"))
	require.Contains(t, out.String(), `"catalog"`)
	require.Contains(t, out.String(), `"2.0"`)
}

func TestBoundedMiseInspectionAndUpdate(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	mux := http.NewServeMux()
	mux.Handle("/api/v3/", http.StripPrefix("/api/v3", mux))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("ATMOS_TOOLCHAIN_GITHUB_API_URL", server.URL)
	t.Setenv("ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL", server.URL)
	registry.RegisterDefaultRegistry(func() registry.ToolRegistry {
		return aqua.NewAquaRegistry(aqua.WithRegistryBaseURL(server.URL), aqua.WithGitHubBaseURL(server.URL))
	})
	t.Cleanup(func() { registry.RegisterDefaultRegistry(NewAquaRegistry) })
	mux.HandleFunc("/registry.yaml", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "packages: []\n") })
	for _, owner := range []string{"old", "new"} {
		mux.HandleFunc("/pkgs/"+owner+"/tool/registry.yaml", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, "packages:\n  - type: http\n    repo_owner: %s\n    repo_name: tool\n    version_source: github_tag\n    url: %s/assets/%s\n    format: raw\n", owner, server.URL, owner)
		})
		mux.HandleFunc("/assets/"+installer.EnsureWindowsExeExtension(owner), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, owner+" payload") })
		mux.HandleFunc("/repos/"+owner+"/tool/tags", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("per_page") == "1" {
				fmt.Fprint(w, `[{"name":"1.9.0"}]`)
				return
			}
			if owner == "old" {
				fmt.Fprint(w, `[{"name":"9.9.0"},{"name":"1.9.0"}]`)
				return
			}
			fmt.Fprint(w, `[{"name":"3.1.0"},{"name":"2.0.0"}]`)
		})
	}
	catalog := filepath.Join(root, "catalog")
	require.NoError(t, os.Mkdir(catalog, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(catalog, "widget.toml"), []byte(`aliases=["wdg"]
backends=[{full="aqua:old/tool",max_version="2.0.0"},"aqua:new/tool"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions"), Registries: []schema.ToolchainRegistry{{Name: "team", Type: "mise", Source: catalog}}}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mise:wdg 1.9.0\n"), 0o600))
	out := captureDataOutput(t)
	const locator = "mise:team/widget"
	require.NoError(t, ListToolVersions(false, 0, locator, "json"))
	var selected ToolVersionInfo
	require.NoError(t, json.Unmarshal(out.Bytes(), &selected))
	require.Equal(t, "1.9.0", selected.Version)
	require.Equal(t, "aqua:old/tool", selected.Backend)
	for _, args := range []struct {
		name     string
		limit    int
		expected []string
	}{
		{locator, 0, []string{"1.9.0", "2.0.0", "3.1.0"}},
		{"", 0, []string{"1.9.0", "2.0.0", "3.1.0"}},
		{locator, 1, []string{"3.1.0"}},
	} {
		out.Reset()
		require.NoError(t, ListToolVersions(true, args.limit, args.name, "json"))
		var row ToolVersionList
		if args.name == "" {
			var all []ToolVersionList
			require.NoError(t, json.Unmarshal(out.Bytes(), &all))
			require.Len(t, all, 1)
			row = all[0]
		} else {
			require.NoError(t, json.Unmarshal(out.Bytes(), &row))
		}
		var got []string
		for _, v := range row.Versions {
			got = append(got, v.Version)
		}
		require.Equal(t, args.expected, got)
	}
	out.Reset()
	require.NoError(t, InfoExec(locator+"@1.9.0", "table"))
	scoped, _, _, err := NewInstaller().BindToolSpec(locator, "1.9.0")
	require.NoError(t, err)
	_, err = scoped.MiseManifestKey(map[string][]string{"mise:wdg": {"1.9.0"}, "mise:team/wdg": {"2.0.0"}})
	require.ErrorContains(t, err, "conflicting mise declarations")
	_, err = NewInstaller().BoundCandidates()
	require.Error(t, err)
	for _, name := range []string{locator, locator + "@latest", locator + "@1.9.0"} {
		out.Reset()
		require.NoError(t, InfoExec(name, "json"))
		var info struct {
			Configured []string `json:"configured_versions"`
			Backend    string
			Version    string `json:"selected_version"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &info))
		require.Equal(t, []string{"1.9.0"}, info.Configured)
		require.Equal(t, "aqua:old/tool", info.Backend)
		require.Equal(t, "1.9.0", info.Version)
	}
	updated := updateOneTool("mise:wdg", UpdateOptions{})
	require.Equal(t, updateResultUpdated, updated.result, updated.message)
	configured, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"mise:wdg": {"3.1.0"}}, configured.Tools)
	selectedPath, err := findBinaryPath("mise:wdg")
	require.NoError(t, err)
	asset, err := os.ReadFile(selectedPath)
	require.NoError(t, err)
	require.Equal(t, "new payload", string(asset))
	proxy := schema.ToolchainProxy{Tool: "mise:wdg"}
	t.Setenv(ProxyVersionsFileEnv, cfg.Toolchain.VersionsFile)
	result, err := resolveProxyBinary("shortcut", proxy)
	require.NoError(t, err)
	require.Equal(t, selectedPath, result)
	require.NoError(t, NewInstaller().Uninstall("new", "tool", "3.1.0"))
	result, err = resolveProxyBinary("shortcut", proxy)
	require.NoError(t, err)
	require.Equal(t, selectedPath, result)
}
