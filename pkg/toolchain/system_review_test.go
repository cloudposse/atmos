package toolchain

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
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
