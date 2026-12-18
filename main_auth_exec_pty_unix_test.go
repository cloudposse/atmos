//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A PTY on stdin does not mean the kernel delivered SIGINT to the child.
// This PTY is not a controlling terminal, so only Atmos receives the signal.
func TestMainAuthExecPTYParentOnlyInterrupt(t *testing.T) {
	testAuthExecPTYInterrupt(t, false)
}

func TestMainAuthExecPTYTerminalInterrupt(t *testing.T) {
	testAuthExecPTYInterrupt(t, true)
}

func TestMainAuthExecPTYKillsIgnoringChild(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})
	dir, process, _ := startAuthExecSignalProcess(t, 0, true, func(command *exec.Cmd) {
		command.Stdin = slave
		command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	})
	ready := readAuthExecSignalReady(t, dir, process)
	require.NoError(t, process.command.Process.Signal(syscall.SIGTERM))
	assertAuthExecSignalStillRunning(t, process)
	assertAuthExecSignalFiles(t, ready)
	waitAuthExecSignalProcess(t, process, 128+int(syscall.SIGKILL))
	assertAuthExecSignalRemoved(t, ready)
}

func testAuthExecPTYInterrupt(t *testing.T, controlling bool) {
	t.Helper()
	master, slave, err := pty.Open()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})
	dir, process, _ := startAuthExecSignalProcess(t, 7, false, func(command *exec.Cmd) {
		command.Stdin = slave
		if controlling {
			command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		}
	})
	ready := readAuthExecSignalReady(t, dir, process)
	if controlling {
		_, err = master.Write([]byte{3}) // The terminal sends Ctrl-C to its foreground group.
		require.NoError(t, err)
	} else {
		require.NoError(t, process.command.Process.Signal(syscall.SIGINT))
	}
	awaitAuthExecSignalFile(t, filepath.Join(dir, "received"), process)
	received, err := os.ReadFile(filepath.Join(dir, "received"))
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(int(syscall.SIGINT)), string(received))
	if controlling {
		// Ctrl-C is an interactive event. The child can stay open beyond the shutdown grace period.
		select {
		case <-process.done:
			t.Fatal("terminal Ctrl-C terminated the session")
		case <-time.After(2500 * time.Millisecond):
		}
	}
	assertAuthExecSignalStillRunning(t, process)
	assertAuthExecSignalFiles(t, ready)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
	waitAuthExecSignalProcess(t, process, 7)
	assertAuthExecSignalRemoved(t, ready)
}

// TestMainAuthShellPTYTerminalInterrupt exercises the shell entrypoint with a real foreground terminal.
func TestMainAuthShellPTYTerminalInterrupt(t *testing.T) {
	t.Setenv(authSignalCommandEnv, "shell")
	testAuthExecPTYInterrupt(t, true)
}

// TestMainAuthExecDirectChild verifies non-terminal commands do not acquire a numeric group to signal.
func TestMainAuthExecDirectChild(t *testing.T) {
	dir, process, _ := startAuthExecSignalProcess(t, 0, false)
	ready := readAuthExecSignalReady(t, dir, process)
	parentGroup, err := unix.Getpgid(process.command.Process.Pid)
	require.NoError(t, err)
	childGroup, err := unix.Getpgid(ready.PID)
	require.NoError(t, err)
	assert.Equal(t, parentGroup, childGroup)
	require.NoError(t, process.command.Process.Signal(syscall.SIGTERM))
	awaitAuthExecSignalFile(t, filepath.Join(dir, "received"), process)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
	waitAuthExecSignalProcess(t, process, 0)
	assertAuthExecSignalRemoved(t, ready)
}
