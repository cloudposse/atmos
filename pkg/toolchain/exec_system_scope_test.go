package toolchain

import (
	"os"
	"os/exec"
	"path/filepath"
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
