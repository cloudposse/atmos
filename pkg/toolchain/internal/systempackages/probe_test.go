package systempackages

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func fakeManager(t *testing.T, dir, name, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager fixture")
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o700))
}

func TestProbeManager(t *testing.T) {
	ctx := context.Background()
	dir, pathErr := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, pathErr)
	t.Setenv("PATH", dir)
	bin := filepath.Join(dir, "hash-jq-1.7", "bin")
	require.NoError(t, os.MkdirAll(bin, 0o700))
	executable := filepath.Join(bin, "jq")
	require.NoError(t, os.WriteFile(executable, []byte("jq"), 0o700))
	t.Setenv("BIN", executable)
	t.Setenv("STORE", filepath.Dir(bin))
	fakeManager(t, dir, "apt-cache", `printf 'jq:\n Installed: 1:1.7-2\n Candidate: 1:1.7-2\n   1.6-3 500\n'`)
	fakeManager(t, dir, "dpkg-query", `echo "$BIN"`)
	fakeManager(t, dir, "apk", `if [ "$1" = policy ]; then printf 'jq policy:\n  1.7-r0:\n    lib/apk/db/installed\n'; else echo "$BIN"; fi`)
	keg := filepath.Join(dir, "Cellar", "jq@1", "1.7")
	require.NoError(t, os.MkdirAll(keg, 0o700))
	require.NoError(t, os.Symlink(bin, filepath.Join(keg, "bin")))
	t.Setenv("KEG", keg)
	fakeManager(t, dir, "brew", `if [ "$1" = info ]; then echo '{"formulae":[{"versions":{"stable":"1.8"},"installed":[{"version":"1.7"}]}]}'; else echo "$KEG"; fi`)
	fakeManager(t, dir, "nix", `if [ "$1" = eval ]; then echo 1.8; else printf '{"elements":{"jq":{"originalUrl":"nixpkgs","attrPath":"legacyPackages.system.jq","storePaths":["%s"],"active":true}}}' "$STORE"; fi`)
	for _, m := range []struct{ manager, name, installed string }{{"apt", "jq", "1:1.7-2"}, {"apk", "jq", "1.7-r0"}, {"brew", "jq@1", "1.7"}, {"nix", "nixpkgs#jq", "1.7"}} {
		t.Run(m.manager, func(t *testing.T) {
			require.True(t, Available(m.manager))
			got, err := Inspect(ctx, m.manager, m.name, "jq", dir)
			require.NoError(t, err)
			if m.manager == "brew" {
				require.Equal(t, filepath.Join(keg, "bin", "jq"), got.Binary)
			} else {
				require.Equal(t, executable, got.Binary)
			}
			require.Equal(t, m.installed, got.Installed)
			for _, r := range []string{"present", "1.7", ">=1.0 <2.0", m.installed} {
				require.True(t, Matches(m.manager, got.Installed, r))
			}
			for _, r := range []string{"2.0", "<1.6", "> = fail"} {
				require.False(t, Matches(m.manager, got.Installed, r))
			}
			e, err := Inspect(ctx, m.manager, m.name, "headers", dir)
			require.NoError(t, err)
			require.Empty(t, e.Binary)
		})
	}
	for _, m := range []string{"apt", "apk", "brew", "nix", "unknown"} {
		_, err := Inspect(ctx, m, "--oops", "jq", dir)
		require.Error(t, err)
		_, err = Inspect(ctx, m, "jq", "../jq", dir)
		require.Error(t, err)
	}
	for _, m := range []string{"apt-cache", "apk", "nix", "brew", "dpkg-query"} {
		fakeManager(t, dir, m, "echo broken >&2; exit 1")
	}
	for _, m := range []string{"apt", "apk", "brew", "nix"} {
		name := "jq"
		if m == "nix" {
			name = "nixpkgs#jq"
		}
		_, err := Inspect(ctx, m, name, "jq", dir)
		require.ErrorContains(t, err, "broken")
	}
	fakeManager(t, dir, "nix", `if [ "$1" = eval ];then echo "does not provide attribute" >&2;exit 1;else echo '{"elements":{}}';fi`)
	fakeManager(t, dir, "brew", "echo 'No available formula' >&2; exit 1")
	for _, m := range []string{"nix", "brew"} {
		name := "jq"
		if m == "nix" {
			name = "nixpkgs#jq"
		}
		e, err := Inspect(ctx, m, name, "jq", dir)
		require.NoError(t, err)
		require.Empty(t, e.Versions)
	}
	fakeManager(t, dir, "nix", `if [ "$1" = eval ];then echo 1.7;else echo invalid;fi`)
	e, err := Inspect(ctx, "nix", "nixpkgs#jq", "jq", filepath.Join(dir, "missing"))
	require.NoError(t, err)
	require.Empty(t, e.Installed)
	_, err = Inspect(ctx, "nix", "nixpkgs#jq", "jq", dir)
	require.Error(t, err)
	for _, output := range []string{"bad", "{}", `{"formulae":[]}`} {
		fakeManager(t, dir, "brew", "echo '"+output+"'")
		e, err := Inspect(ctx, "brew", "jq", "jq", dir)
		if output != `{"formulae":[]}` {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			require.Empty(t, e.Installed)
		}
	}
	require.False(t, Matches("apt", "", "present"))
	for _, tc := range []struct{ os, manager string }{{"ID=alpine", "apk"}, {"ID=nixos", "nix"}, {"ID=ubuntu", "apt"}, {"ID_LIKE=\"debian linux\"", "apt"}, {"ID=unknown", ""}} {
		require.Equal(t, tc.manager, distributionManager(tc.os))
	}
	require.Contains(t, []string{"", "apt", "apk", "brew", "nix"}, Host())
}

func TestAlternateTransactions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, m := range []struct {
		name, operand string
		args          []string
	}{{"brew", "openssl@3", []string{"install", "--formula", "--", "openssl@3"}}, {"nix", "nixpkgs#jq", []string{"profile", "install", "--profile", dir, "--", "nixpkgs#jq"}}} {
		tx, err := PlanFor(m.name, dir, []Selection{{Name: m.operand, Requested: "present"}})
		require.NoError(t, err)
		cmd, args := tx.Command()
		require.Equal(t, m.name, cmd)
		require.Equal(t, m.args, args)
		fakeManager(t, dir, m.name, "echo live")
		var live bytes.Buffer
		require.NoError(t, tx.RunWithOutput(context.Background(), &live, false))
		require.Contains(t, live.String(), "live")
		require.ErrorContains(t, tx.RunWithOutput(context.Background(), nil, true), "sudo")
	}
	_, err := Plan("nix", nil)
	require.ErrorIs(t, err, errInvalidTransaction)
	_, err = Plan("unknown", nil)
	require.ErrorIs(t, err, errInvalidTransaction)
}
