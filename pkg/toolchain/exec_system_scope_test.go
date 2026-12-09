package toolchain

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestExecSystemScopeNested(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq.ready"), nil, 0o600))
	write := func(path, body string) { require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700)) }
	write(filepath.Join(root, "jq"), "echo shadow")
	write(filepath.Join(root, "sibling"), "echo ambient")
	write(filepath.Join(root, "1.7", "bin", "sibling"), "echo unwanted")
	write(filepath.Join(root, "1.7", "bin", "jq"), `if [ "$1" = child ]; then echo selected; else { jq child; sibling; } > "$ROOT/output"; fi`)
	saved := execFunc
	t.Cleanup(func() { execFunc = saved })
	// Earlier tests inject an exec recorder. Use a subprocess with the exact environment passed here.
	execFunc = func(binary string, args, env []string) error {
		cmd := exec.Command(binary, args[1:]...)
		cmd.Env = env
		return cmd.Run()
	}
	require.NoError(t, RunExecCommand(NewInstaller(), []string{"system:jq@1.7"}))
	out, err := os.ReadFile(filepath.Join(root, "output"))
	require.NoError(t, err)
	require.Equal(t, "selected\nambient\n", string(out))
}

func TestSystemLookupFailures(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	require.ErrorContains(t, RunExecCommand(NewInstaller(), []string{"system:jq@1.8"}), "packages install")
	require.Error(t, WhichExec("system:jq@1.8"))
	require.ErrorIs(t, RunExecCommand(NewInstaller(), []string{"acme/missing@1.0"}), ErrToolNotFound)
	manifest := &ToolVersions{Tools: map[string][]string{"system:jq": {"1.7"}}}
	_, _, err := buildPathEntries(manifest, NewInstaller(), false)
	require.ErrorIs(t, err, ErrToolNotFound)
	cfg.Toolchain.Prefer = []string{"bad"}
	_, _, err = buildPathEntries(manifest, NewInstaller(), false)
	require.ErrorContains(t, err, "unknown")
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq.ready"), nil, 0o600))
	cfg.Toolchain.FrozenLockFile = true
	require.Error(t, WhichExec("acme/example@1.0"))
	require.Error(t, RunExecCommand(NewInstaller(), []string{"acme/example@1.0"}))
	_, _, err = buildPathEntries(&ToolVersions{Tools: map[string][]string{"acme/example": {"1.0"}}}, NewInstaller(), false)
	require.Error(t, err)
}

func TestExternalPathSelection(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Aliases = map[string]string{"query": "jq", "another": "jq", "bad": "bad", "headers": "project/headers"}
	capture := func(name string, pins ...string) {
		manifest := &ToolVersions{Tools: map[string][]string{name: pins}}
		require.NoError(t, SaveToolVersions(cfg.Toolchain.VersionsFile, manifest))
	}
	capture("jq", VersionSystem)
	native := filepath.Join(root, "native")
	require.NoError(t, os.Mkdir(native, 0o700))
	binary := filepath.Join(root, "jq")
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\nprintf 'ambient'"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(native, "jq"), []byte("#!/bin/sh\nprintf 'managed'"), 0o700))
	defer func(previous func(string, []string, []string) error) { execFunc = previous }(execFunc)
	execFunc = func(p string, args, env []string) error {
		require.Equal(t, binary, p)
		return nil
	}
	for _, name := range []string{"jq", "query", "another@system"} {
		p, err := findBinaryPath(name)
		require.NoError(t, err)
		require.Equal(t, binary, p)
		require.NoError(t, RunExecCommand(NewInstaller(), []string{name}))
	}
	sel, err := inspectSystem("query", "")
	require.NoError(t, err)
	require.Equal(t, managerPath, sel.Manager)
	for _, all := range []bool{true, false} {
		versions, err := sel.versionList(all, 1)
		require.NoError(t, err)
		require.Equal(t, []ToolVersionListEntry{{Version: VersionSystem, Default: true, Installed: true}}, versions.Versions)
	}
	cfg.Toolchain.FrozenLockFile = true
	require.NoError(t, RunExecCommand(NewInstaller(), []string{"query"}))
	require.NoFileExists(t, filepath.Join(root, "toolchain.lock.yaml"))
	manifest := &ToolVersions{Tools: map[string][]string{"jq": {VersionSystem}}}
	dirs, tools, err := buildPathEntries(manifest, NewInstaller(), false)
	require.NoError(t, err)
	require.Empty(t, dirs)
	require.Equal(t, []ToolPath{{Tool: "jq", Version: VersionSystem, Path: root}}, tools)
	rows, err := systemRows(manifest)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.True(t, rows[0].isDefault && rows[0].isInstalled)
	require.Equal(t, managerPath, rows[0].registry)
	t.Setenv("_ATMOS_TOOLCHAIN_PATH", native)
	t.Setenv("PATH", native+string(os.PathListSeparator)+root)
	paths, _, err := buildPathEntries(&ToolVersions{Tools: map[string][]string{"jq": {VersionSystem}}}, NewInstaller(), false)
	require.NoError(t, err)
	require.Len(t, paths, 1)
	out, err := exec.Command(filepath.Join(paths[0], "jq")).Output()
	require.NoError(t, err)
	require.Equal(t, "ambient", string(out))
	require.NoError(t, os.Remove(binary))
	require.ErrorContains(t, RunExecCommand(NewInstaller(), []string{"query"}), "missing from PATH")
	require.ErrorContains(t, WhichExec("jq"), "missing from PATH")
	cfg.Toolchain.FrozenLockFile = false
	require.NoError(t, RunLock([]string{"query"}, LockOptions{MaxConcurrency: 1}))
	require.NoError(t, RunLock(nil, LockOptions{MaxConcurrency: 1}))
	for _, bad := range []string{"bad", "../jq", "headers", "system:jq"} {
		_, err := ResolvePathRequest(cfg, bad, VersionSystem)
		require.Error(t, err)
	}
	s, err := ResolvePathRequest(cfg, "jq", "1.7")
	require.NoError(t, err)
	require.Nil(t, s)
	capture("another", VersionSystem)
	omitted, err := ResolvePathRequest(cfg, "jq", "")
	require.NoError(t, err)
	require.False(t, omitted.Ready)
	require.NoError(t, os.Remove(cfg.Toolchain.VersionsFile))
	omitted, err = ResolvePathRequest(cfg, "jq", "")
	require.NoError(t, err)
	require.Nil(t, omitted)
}

func TestExternalPathProxy(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Proxies = map[string]schema.ToolchainProxy{"jq": {Tool: "jq"}}
	t.Setenv(ProxyVersionsFileEnv, cfg.Toolchain.VersionsFile)
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("jq system\n"), 0o600))
	proxy := ProxyDir(cfg)
	require.NoError(t, os.MkdirAll(proxy, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(proxy, "jq"), []byte("#!/bin/sh\nexit 42"), 0o700))
	alias := filepath.Join(root, "proxy-alias")
	require.NoError(t, os.Symlink(proxy, alias))
	t.Setenv("PATH", strings.Join([]string{alias, strings.Join([]string{proxy, "."}, string(os.PathSeparator)), root}, string(os.PathListSeparator)))
	_, err := resolveProxyBinary("jq", cfg.Toolchain.Proxies["jq"])
	require.ErrorContains(t, err, "missing from PATH")
	bin := filepath.Join(root, "jq")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexit 0"), 0o700))
	chosen, err := resolveProxyBinary("jq", cfg.Toolchain.Proxies["jq"])
	require.NoError(t, err)
	require.Equal(t, bin, chosen)
}

func TestExternalPathChildProcess(t *testing.T) {
	const mode = "ATMOS_TEST_PATH_CHILD"
	switch os.Getenv(mode) {
	case "lookup":
		sub := exec.Command("jq", "-test.run=^TestExternalPathChildProcess$")
		sub.Env = append(os.Environ(), mode+"=ambient")
		out, err := sub.CombinedOutput()
		require.NoError(t, err, string(out))
		fmt.Print(string(out))
		return
	case "ambient":
		fmt.Println("ambient executable selected")
		return
	}
	saved := GetAtmosConfig()
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root, VersionsFile: filepath.Join(root, ".tool-versions")}}
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(saved) })
	managed, ambient := filepath.Join(root, "managed"), filepath.Join(root, "ambient")
	for _, dir := range []string{managed, ambient} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	name := "jq"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	require.NoError(t, err)
	source := filepath.Join(ambient, name)
	// A hard link to this running test executable cannot be removed on Windows.
	data, err := os.ReadFile(self)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(source, data, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(managed, name), []byte("wrong executable"), 0o700))
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("PATH", strings.Join([]string{managed, ambient}, string(os.PathListSeparator)))
	t.Setenv(ManagedPathEnv, managed)
	previous := execFunc
	t.Cleanup(func() { execFunc = previous })
	execFunc = func(binary string, _ []string, env []string) error {
		require.Equal(t, source, binary)
		cmd := exec.Command(self, "-test.run=^TestExternalPathChildProcess$")
		env = append(env, mode+"=lookup")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		require.Contains(t, string(out), "ambient executable selected")
		return nil
	}
	require.NoError(t, RunExecCommand(NewInstaller(), []string{"jq@system"}))
}

func TestExecTracksManagedDirectoryForNestedSystem(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	ambient := filepath.Join(root, "probe")
	require.NoError(t, os.WriteFile(ambient, []byte("ambient"), 0o700))
	installer := NewInstallerForConfig(cfg)
	managed := installer.GetBinaryPath("acme", "probe", "1.2.3", "probe")
	require.NoError(t, os.MkdirAll(filepath.Dir(managed), 0o700))
	require.NoError(t, os.WriteFile(managed, []byte("managed"), 0o700))
	t.Setenv(ManagedPathEnv, "")
	previous := execFunc
	t.Cleanup(func() { execFunc = previous })
	execFunc = func(binary string, _ []string, env []string) error {
		require.Equal(t, managed, binary)
		for _, pair := range env {
			k, v, _ := strings.Cut(pair, "=")
			if k == ManagedPathEnv || strings.EqualFold(k, "PATH") {
				t.Setenv(k, v)
			}
		}
		found, err := lookupExternalCommand(cfg, "probe")
		require.NoError(t, err)
		require.Equal(t, ambient, found)
		return nil
	}
	require.NoError(t, RunExecCommand(installer, []string{"acme/probe@1.2.3"}))
}
