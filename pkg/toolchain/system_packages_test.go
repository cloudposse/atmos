package toolchain

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/lockfile"
	"github.com/stretchr/testify/require"
)

func packageFixture(t *testing.T) (*schema.AtmosConfiguration, string) {
	t.Helper()
	captureDataOutput(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell package manager")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("PATH", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("ATMOS_XDG_DATA_HOME", root)
	t.Setenv("ROOT", root)
	cfg := &schema.AtmosConfiguration{BasePathAbsolute: root, Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions"), Prefer: []string{"brew", "atmos"}, Aliases: map[string]string{"headers": "project/headers", "data": "system:jq", "jq": "jqlang/jq"}, Registries: []schema.ToolchainRegistry{{Name: "local", Type: "atmos", Tools: map[string]any{"project/headers": map[string]any{"type": "system", "managers": map[string]any{"brew": "openssl@3"}}}}}}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	toolRoot := filepath.Join(root, "1.7", "bin")
	require.NoError(t, os.MkdirAll(toolRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(toolRoot, "jq"), []byte("#!/bin/sh\necho good"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "brew"), []byte(`#!/bin/sh
case "$1" in
info)
 for pkg; do :; done
 if [ -f "$ROOT/$pkg.ready" ];then installed='[{"version":"1.7"}]';else installed='[]';fi
 printf '{"formulae":[{"versions":{"stable":"1.7"},"installed":%s}]}\n' "$installed";;
--prefix) echo "$ROOT/1.7";;
install) echo "$*" >> "$ROOT/invocations"; shift 3;for pkg;do : > "$ROOT/$pkg.ready";done; echo 'manager progress';exit "${EXIT_CODE:-0}";;
esac`), 0o700))
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("system:jq 1.7\nheaders present\n"), 0o600))
	return cfg, root
}

func TestSystemPackageLifecycle(t *testing.T) {
	cfg, dir := packageFixture(t)
	ctx := t.Context()
	for _, tc := range []struct {
		name, pin string
		wantErr   bool
	}{{"system:jq", "latest", true}, {"system:jq", "1.8", true}, {"system:jq", "1.7", false}, {"headers", "present", false}} {
		err := AddToolVersion(tc.name, tc.pin, false)
		if tc.wantErr {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
	}
	run := func(action string, args []string, display InstallDisplay) error {
		handled, err := RunPackageRequests(ctx, args, PackageOptions{OnlyPackages: true, Action: action, MaxConcurrency: 2, Display: display})
		require.True(t, handled)
		return err
	}
	for _, action := range []string{"status", "preview"} {
		require.NoError(t, run(action, nil, nil))
		_, err := os.Stat(filepath.Join(dir, "invocations"))
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	for _, args := range [][]string{{"other@1"}, {"system:jq@"}, {"system:jq@1", "system:jq@2"}, {"system:jq@latest"}} {
		require.Error(t, run("install", args, nil))
	}
	var live bytes.Buffer
	require.NoError(t, run("install", nil, func(label string, run func(io.Writer) error) error {
		require.Contains(t, label, "(brew)")
		return run(&live)
	}))
	require.Contains(t, live.String(), "manager progress")
	require.NoError(t, run("install", []string{"system:jq@1.7", "headers@present"}, nil))
	invocations, err := os.ReadFile(filepath.Join(dir, "invocations"))
	require.NoError(t, err)
	require.Equal(t, "install --formula -- openssl@3 jq\n", string(invocations))
	for _, name := range []string{"headers", "system:jq", "data"} {
		s, err := ResolveSystem(ctx, cfg, name, "", false)
		require.NoError(t, err)
		require.True(t, s.Ready)
		require.Equal(t, "brew", s.Manager)
		for _, format := range []string{"json", "yaml", "table"} {
			require.NoError(t, InfoExec(name, format))
		}
		require.NoError(t, ListToolVersions(true, 2, name, "json"))
		require.NoError(t, ListToolVersions(false, 0, name, "plain"))
		require.NoError(t, ListToolVersions(false, 0, name, "table"))
	}
	require.NoError(t, ListToolVersions(true, 2, "", "json"))
	require.NoError(t, RunListWithOptions("json", true, false))
	require.NoError(t, run("status", nil, nil))
	require.NoError(t, WhichExec("system:jq"))
	require.ErrorContains(t, WhichExec("headers"), "no executable")
	require.NoError(t, RunExecCommandWithOptions(NewInstaller(), []string{"system:jq@1.7", "-V"}, true))
	require.ErrorContains(t, RunExecCommand(NewInstaller(), []string{"headers"}), "no executable")
	manifest, err := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, err)
	paths, _, err := buildPathEntries(manifest, NewInstaller(), false)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	path, err := os.Readlink(filepath.Join(paths[0], "jq"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "1.7", "bin", "jq"), path)
	s, err := inspectSystem("headers", "9")
	require.NoError(t, err)
	require.Equal(t, "unavailable", s.state())
	_, err = EnsureSystemDependency(cfg, s, false)
	require.ErrorIs(t, err, ErrToolNotFound)
	cfg.Toolchain.Prefer = []string{"unknown"}
	_, err = ResolveSystem(ctx, cfg, "headers", "present", true)
	require.ErrorContains(t, err, "unknown")
}

func TestSystemNativeFallback(t *testing.T) {
	cfg, dir := packageFixture(t)
	ctx := t.Context()
	cfg.Toolchain.Prefer = []string{"nix", "atmos", "atmos"}
	s, err := ResolveSystem(ctx, cfg, "system:jq", "1.7", false)
	require.NoError(t, err)
	require.Equal(t, "atmos", s.Manager)
	require.False(t, s.Ready)
	require.NotEmpty(t, s.Reasons)
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	_, err = EnsureSystemDependency(cfg, s, true)
	require.ErrorIs(t, err, ErrToolNotFound)
	path := NewInstaller().GetBinaryPath("jqlang", "jq", "1.7", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nexit 0"), 0o700))
	s, err = ResolveSystem(ctx, cfg, "system:jq", "1.7", false)
	require.NoError(t, err)
	require.True(t, s.Ready)
	require.Equal(t, path, s.Binary)
	s, err = ResolveSystem(ctx, cfg, "system:jq", ">=1.0 <2", false)
	require.NoError(t, err)
	require.Equal(t, "1.7", s.Pin)
	_, err = ResolveSystem(ctx, cfg, "system:jq", "present", false)
	require.ErrorIs(t, err, errSystemUnavailable)
	cfg.Toolchain.FrozenLockFile = true
	_, err = ResolveSystem(ctx, cfg, "system:jq", "1.7", false)
	require.Error(t, err)
	cfg.Toolchain.FrozenLockFile = false
	cfg.Toolchain.Aliases["loop"] = "system:loop"
	_, err = ResolveSystem(ctx, cfg, "loop", "1.7", false)
	require.ErrorContains(t, err, "circular")
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, os.Remove(filepath.Join(dir, "brew")))
	_, err = ResolveSystem(ctx, cfg, "system:jq", "1.7", true)
	require.ErrorIs(t, err, errSystemUnavailable)
	for _, name := range []string{"system:.", "system:..", "system:x y", "system:x:y"} {
		_, err := SystemRecipe(cfg, name)
		require.ErrorIs(t, err, ErrInvalidToolSpec)
	}
	require.Empty(t, matchingNative([]string{"3.1", "2.1"}, "<1"))
	lock, err := systemLockPath(cfg, "nix")
	require.NoError(t, err)
	require.NotEmpty(t, lock)
}

func TestSystemPartialFailure(t *testing.T) {
	cfg, dir := packageFixture(t)
	ctx := context.Background()
	t.Setenv("EXIT_CODE", "17")
	handled, err := RunPackageRequests(ctx, nil, PackageOptions{Action: "install", OnlyPackages: true})
	require.True(t, handled)
	require.ErrorContains(t, err, "exit status 17")
	require.ErrorContains(t, err, "manager progress")
	s, err := ResolveSystem(ctx, cfg, "headers", "present", true)
	require.NoError(t, err)
	require.True(t, s.Ready)
	require.NoError(t, os.Remove(filepath.Join(dir, "jq.ready")))
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = RunPackageRequests(ctx, nil, PackageOptions{Action: "install", OnlyPackages: true})
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "cancel"))
}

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

func TestManifestCommentsSurvivePackageEdits(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	file := filepath.Join(t.TempDir(), ".tool-versions")
	original := "# shared by mise and Atmos\r\n  jq\t1.7  # main pin\r\n  jq system # fallback\r\n\r\nplugin ref:topic#3\r\nold 1 # old note\r\nunused 2"
	require.NoError(t, os.WriteFile(file, []byte(original), 0o600))
	versions, err := LoadToolVersions(file)
	require.NoError(t, err)
	require.Equal(t, []string{"1.7", "system"}, versions.Tools["jq"])
	require.Equal(t, []string{"ref:topic#3"}, versions.Tools["plugin"])
	require.NoError(t, SaveToolVersions(file, versions))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, original, string(data))
	delete(versions.Tools, "old")
	delete(versions.Tools, "unused")
	AddVersionToTool(versions, "jq", "1.8", true)
	AddVersionToTool(versions, "yq", "system", true)
	require.NoError(t, SaveToolVersions(file, versions))
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "# shared by mise and Atmos\r\n  jq 1.8  # main pin\r\n  # fallback\r\n\r\nplugin ref:topic#3\r\n# old note\r\nyq system\r\n", string(data))
	require.NoError(t, os.WriteFile(file, []byte("bad # missing pin\nyq system # ok"), 0o600))
	_, err = LoadToolVersions(file)
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	versions, err = LoadToolVersionsLenient(file)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"yq": {"system"}}, versions.Tools)
}

func TestManifestEditsAtEndOfFile(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	file := filepath.Join(t.TempDir(), ".tool-versions")
	require.NoError(t, os.WriteFile(file, []byte("# maintained by the build team"), 0o600))
	manifest := &ToolVersions{Tools: map[string][]string{"sh": {"system"}}}
	require.NoError(t, SaveToolVersions(file, manifest))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "# maintained by the build team\nsh system\n", string(data))
	manifest.Tools["sh"] = []string{""}
	require.ErrorIs(t, SaveToolVersions(file, manifest), ErrInvalidToolSpec)
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, data, after)
	require.Error(t, saveToolVersionsUnlocked(t.TempDir(), &ToolVersions{Tools: map[string][]string{"jq": {"1.0"}}}))
}

func TestPackagePreviewValidatesNativeSpec(t *testing.T) {
	cfg, _ := packageFixture(t)
	p := &packagePlan{cfg: cfg, native: []string{"bad/name/extra@1"}}
	require.ErrorContains(t, p.preview(), "resolve bad/name/extra@1 for install preview")
	p.native = []string{"@1"}
	require.Error(t, p.preview())
	cfg.Toolchain.Registries[0].Tools["fixture/native"] = map[string]any{"type": "http", "url": "https://example.invalid/native"}
	p.native = []string{"fixture/native@1"}
	require.NoError(t, p.preview())
}

func TestPackagePreviewUsesManifestVersion(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Name: "team", Type: "mise", Source: root}}
	require.NoError(t, os.WriteFile(filepath.Join(root, "demo.toml"), []byte(`backends=[{full="aqua:vendor/old",max_version="1.9"},"aqua:vendor/new"]`), 0o600))
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("mise:team/demo 2.0\n"), 0o600))
	p := packagePlan{cfg: cfg, native: []string{"mise:team/demo"}}
	out := captureUITestOutput(t, func() { require.NoError(t, p.preview()) })
	require.Contains(t, out, "vendor/new")
}

func TestExplicitInfoToleratesMalformedManifest(t *testing.T) {
	cfg, _ := packageFixture(t)
	cfg.Toolchain.Registries[0].Tools["fixture/native"] = map[string]any{"type": "http", "url": "https://example.invalid/native"}
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("unrelated\n"), 0o600))
	require.NoError(t, InfoExec("fixture/native@1", "json"))
	require.ErrorContains(t, InfoExec("fixture/native", "json"), "missing version")
}
