//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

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
	assertAuthExecSignalStillRunning(t, process)
	assertAuthExecSignalFiles(t, ready)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
	waitAuthExecSignalProcess(t, process, 7)
	assertAuthExecSignalRemoved(t, ready)
}
