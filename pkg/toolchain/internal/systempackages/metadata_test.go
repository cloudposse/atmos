package systempackages

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAptApkNativeMetadata(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeManager(t, dir, "apt-cache", `printf 'jq:\n  Installed: (none)\n  Candidate: (none)\n  Version table:\n     1:1.7~rc1-2 500\n        500 https://mirror/debian stable/main amd64 Packages\n'`)
	e, err := Inspect(t.Context(), "apt", "jq", "jq", "")
	require.NoError(t, err)
	require.Equal(t, []string{"1:1.7~rc1-2"}, e.Versions)
	require.Empty(t, e.Candidate)
	require.False(t, Matches("apt", e.Versions[0], "2:1.7~rc1-2"))
	require.True(t, Matches("apt", e.Versions[0], "1.7~rc1"))
	fakeManager(t, dir, "apk", `printf 'other policy:\n  9.0-r0:\n    lib/apk/db/installed\n  8.0-r0:\n    https://mirror\njq policy:\n  3.0-r0:\n    @testing https://edge\n  1.7-r1:\n    https://stable\n  1.6-r2:\n    system/installed\n'`)
	// The package query for installed files must succeed before accepting evidence.
	// Simulate a file list on its own command.
	e, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.NoError(t, err)
	require.Equal(t, "1.7-r1", e.Candidate)
	require.Equal(t, "1.6-r2", e.Installed)
	require.Equal(t, []string{"1.7-r1", "1.6-r2"}, e.Versions)
	require.Empty(t, e.Binary)
	require.False(t, Matches("apk", e.Installed, "1.6-r1"))
	fakeManager(t, dir, "apk", "echo 'WARNING: opening index: Permission denied' >&2")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorContains(t, err, "Permission denied")
	fakeManager(t, dir, "apt-cache", "echo 'E: failed to read the package list' >&2")
	_, err = Inspect(t.Context(), "apt", "jq", "jq", "")
	require.ErrorContains(t, err, "failed to read")
	_, err = query(t.Context(), "missing-binary")
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = query(ctx, "apk", "policy")
	require.ErrorIs(t, err, context.Canceled)
}

func TestBrewBindsKeg(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("PATH", dir)
	keg := filepath.Join(dir, "3.0_2")
	require.NoError(t, os.MkdirAll(filepath.Join(keg, "bin"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(keg, "bin", "ssl"), nil, 0o700))
	t.Setenv("KEG", keg)
	t.Setenv("META", `{"formulae":[{"versions":{"stable":"3.1"},"revision":2,"installed":[{"version":"3.0"},{"version":"3.0_2"}]}]}`)
	fakeManager(t, dir, "brew", `if [ "$1" = info ];then echo "$META";else echo "$KEG";fi`)
	prefix, err := BrewPrefix(t.Context())
	require.NoError(t, err)
	require.Equal(t, keg, prefix)
	e, err := Inspect(t.Context(), "brew", "openssl@3", "ssl", "")
	require.NoError(t, err)
	require.Equal(t, "3.1_2", e.Candidate)
	require.Equal(t, "3.0_2", e.Installed)
	require.Equal(t, filepath.Join(keg, "bin", "ssl"), e.Binary)
	require.True(t, Matches("brew", e.Installed, "3.0"))
	t.Setenv("KEG", dir)
	_, err = Inspect(t.Context(), "brew", "openssl@3", "ssl", "")
	require.ErrorContains(t, err, "installed keg")
	t.Setenv("KEG", "relative")
	_, err = BrewPrefix(t.Context())
	require.ErrorContains(t, err, "invalid prefix")
	_, err = Inspect(t.Context(), "brew", "openssl@3", "ssl", "")
	require.Error(t, err)
	fakeManager(t, dir, "brew", "exit 2")
	_, err = BrewPrefix(t.Context())
	require.Error(t, err)
}

func TestNixManifestGenerations(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeManager(t, dir, "nix", `case "$1" in
	eval) for last;do :;done; case "$last" in
	github:*) echo 1.7-rc.1;; *) echo 1.8;; esac;;
	profile) echo "$META";;
	esac`)
	el := `{"active":true,"originalUrl":"flake:nixpkgs","url":"github:owner/repo/rev","attrPath":"legacyPackages.aarch64-darwin.pkg.jq","storePaths":["/nix/store/hash-named-jq-1.7-rc.1-dev"]}`
	for _, meta := range []string{
		`{"version":3,"elements":{"jq":` + el + `}}`, `{"version":2,"elements":[` + el + `]}`,
		`{"version":1,"elements":[{"active":true,"originalUri":"flake:nixpkgs","uri":"github:owner/repo/rev","attrPath":"pkg.jq","storePaths":["/nix/store/hash-lib-1.7-rc.1"]}]}`,
	} {
		t.Setenv("META", meta)
		e, err := Inspect(t.Context(), "nix", "nixpkgs#pkg.jq", "jq", dir)
		require.NoError(t, err)
		require.Equal(t, "1.8", e.Candidate)
		require.Equal(t, "1.7-rc.1", e.Installed)
		e, err = Inspect(t.Context(), "nix", "nixpkgs#jq", "jq", dir)
		require.NoError(t, err)
		require.Empty(t, e.Installed)
	}
	for _, bad := range []string{"{}", `{"elements":[42]}`, `{"elements":42}`} {
		_, err := nixElements(bad)
		require.Error(t, err)
	}
}

func TestNativeRevisionIsManagerSpecific(t *testing.T) {
	for _, tc := range []struct{ pin, manager string }{
		{"1.7-r2", "apk"}, {"1:1.7-2", "apt"}, {"1.7-2ubuntu1", "apt"}, {"3.1_2", "brew"}, {"1.7~rc2", "apt"},
	} {
		require.Equal(t, tc.manager, PinManager(tc.pin))
		require.True(t, Matches(tc.manager, tc.pin, tc.pin))
		require.False(t, Matches("atmos", tc.pin, tc.pin))
	}
}

func TestDatabaseLockErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		manager, output string
		retry           bool
	}{
		{"apk", "ERROR: Unable to lock database: Resource temporarily unavailable\nERROR: Failed to open apk database: Resource temporarily unavailable", true},
		{"apk", "ERROR: Unable to lock database: Permission denied", false},
		{"apt", "Unpacking jq ...\nE: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 123", false},
		{"brew", "E: Could not get lock /var/lib/dpkg/lock. It is held by process 543", false},
	} {
		tail := diagnosticTail{data: []byte(tc.output)}
		require.Equal(t, tc.retry, databaseLocked(tc.manager, tail))
		tail.truncated = true
		require.False(t, databaseLocked(tc.manager, tail))
	}
}
