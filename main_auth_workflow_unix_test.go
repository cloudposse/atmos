//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"
)

// A prior launch registers the process cleanup before GitLab creates its files.
// A terminal exec must forward SIGTERM and honor the child's own exit status.
func TestGitLabWorkflowShutdown(t *testing.T) {
	t.Setenv(authSignalCommandEnv, "workflow-signal")
	for _, tc := range []struct {
		name, kind   string
		status, want int
	}{
		{"prior cleanup hook", "shell", 7, 143},
		{"terminal success", "exec", 0, 0},
		{"terminal failure", "exec", 7, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, process, _ := startAuthExecSignalProcess(t, tc.status, false, func(cmd *exec.Cmd) {
				configureWorkflowShutdown(t, cmd, tc.kind)
			})
			awaitAuthExecSignalFile(t, filepath.Join(dir, "ready"), process)
			require.NoError(t, process.command.Process.Signal(syscall.SIGTERM))
			received := filepath.Join(dir, "received")
			awaitAuthExecSignalFile(t, received, process)
			data, err := os.ReadFile(received)
			require.NoError(t, err)
			require.Equal(t, strconv.Itoa(int(syscall.SIGTERM)), string(data))
			assertAuthExecSignalStillRunning(t, process)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
			waitAuthExecSignalProcess(t, process, tc.want)
			require.FileExists(t, filepath.Join(dir, "child-exited"))
			dirs, err := filepath.Glob(filepath.Join(dir, "tmp", "atmos-workflow-*"))
			require.NoError(t, err)
			require.Empty(t, dirs)
		})
	}
}

func configureWorkflowShutdown(t *testing.T, cmd *exec.Cmd, kind string) {
	t.Helper()
	cmd.Args = []string{cmd.Path, "-test.run=^TestGitLabWorkflowCredentialFiles$"}
	interactive := "interactive: true"
	if kind == "exec" {
		interactive = ""
		master, slave, err := pty.Open()
		require.NoError(t, err)
		t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
		cmd.Stdin = slave
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	}
	manifest := fmt.Sprintf(`workflows:
  check:
    steps:
      - name: first
        type: shell
        interactive: true
        command: |
          "%[1]s" -test.run=^$
      - name: check
        type: %[2]s
        %[3]s
        identity: runner
        command: |
          exec "%[1]s" -test.run=^TestGitLabWorkflowCredentialFiles$
`, cmd.Path, kind, interactive)
	require.NoError(t, os.WriteFile(filepath.Join(cmd.Dir, "workflow.yaml"), []byte(manifest), 0o600))
}
