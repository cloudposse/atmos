//go:build !windows

package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/signals"
)

func TestChildSharesForegroundTerminal(t *testing.T) {
	const helperEnv = "_ATMOS_TEST_FOREGROUND_TERMINAL_CHECK"
	if os.Getenv(helperEnv) == "1" {
		for _, background := range []bool{false, true} {
			t.Run(fmt.Sprintf("background=%t", background), func(t *testing.T) {
				child := exec.Command(os.Args[0])
				child.Env = append(os.Environ(), helperModeEnv+"="+modeSleep, helperPIDDirEnv+"="+t.TempDir())
				child.Stdin = os.Stdin
				child.SysProcAttr = &syscall.SysProcAttr{Setpgid: background}
				require.NoError(t, child.Start())
				t.Cleanup(func() {
					_ = child.Process.Kill()
					_ = child.Wait()
				})
				assert.Equal(t, !background, childSharesForegroundTerminal(os.Stdin, child.Process.Pid))
			})
		}
		return
	}
	master, slave, err := pty.Open()
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	helper := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChildSharesForegroundTerminal$")
	helper.Env = append(os.Environ(), helperEnv+"=1")
	helper.Stdin = slave
	helper.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	output, err := helper.CombinedOutput()
	require.NoError(t, err, "%s", output)
}

// processGone reports whether pid no longer exists. A zombie that was not
// reaped (possible for orphans in containers without an init process) counts
// as gone: it can no longer run code.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return errors.Is(err, syscall.ESRCH)
	}
	if processIsZombie(pid) {
		return true
	}
	// The process may have disappeared while its state was being inspected.
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func currentProcessGroup() int { return syscall.Getpgrp() }

func processGroupOf(t *testing.T, pid int) int {
	t.Helper()
	pgid, err := syscall.Getpgid(pid)
	require.NoError(t, err)
	return pgid
}

func assertProcessGroupAttr(t *testing.T, cmd *exec.Cmd, wantGrouped bool) {
	t.Helper()
	if wantGrouped {
		require.NotNil(t, cmd.SysProcAttr)
		assert.True(t, cmd.SysProcAttr.Setpgid)
		assert.NotNil(t, cmd.Cancel)
		return
	}
	if cmd.SysProcAttr != nil {
		assert.False(t, cmd.SysProcAttr.Setpgid)
	}
}

// A killed child cannot run even if its parent has not reaped its exit status yet.
func TestProcessGoneRecognizesUnreapedChild(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperModeEnv+"="+modeSleep, helperPIDDirEnv+"="+dir)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	pid := waitForPID(t, dir, "child")
	require.False(t, processGone(pid), "a running child must still be reported alive")
	require.True(t, childAlive(pid, false), "an ungrouped child must be checked by PID")
	require.NoError(t, cmd.Process.Kill())
	// Do not call Wait until cleanup: the exit status must remain unreaped here.
	require.Eventually(t, func() bool { return processGone(pid) }, goneWait, 25*time.Millisecond,
		"a killed, unreaped child must not be mistaken for a running process")
}

func TestDirectCancellationDoesNotSignalReusedPID(t *testing.T) {
	completed := exec.Command(os.Args[0])
	completed.Env = append(os.Environ(), "_ATMOS_TEST_EXIT_ZERO=1")
	require.NoError(t, completed.Run())
	dir := t.TempDir()
	other := exec.Command(os.Args[0])
	other.Env = append(os.Environ(), helperModeEnv+"="+modeSleep, helperPIDDirEnv+"="+dir)
	require.NoError(t, other.Start())
	t.Cleanup(func() {
		_ = other.Process.Kill()
		_ = other.Wait()
	})
	pid := waitForPID(t, dir, "child")
	// Model numeric PID reuse using another test-owned child. The completed
	// os.Process must reject signals even when its exported PID names a live process.
	completed.Process.Pid = pid
	group := &childGroup{cmd: completed}

	forwarded, err := group.cancelSignal(syscall.SIGTERM)
	finishDirectChildCancellation(completed.Process, []os.Signal{syscall.SIGHUP})

	assert.False(t, forwarded)
	assert.ErrorIs(t, err, os.ErrProcessDone)
	assert.False(t, processGone(pid), "neither initial delivery nor escalation may signal the other child")
}

func TestRunShellSession_CancellationKillsDescendants(t *testing.T) {
	dir := t.TempDir()
	killAtCleanup(t, dir, "parent", "child")
	exe, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- RunShellSession(ctx, &ShellSessionSpec{Command: shellQuoteArg(exe), Env: append(os.Environ(), helperModeEnv+"="+modeStubbornParent, helperPIDDirEnv+"="+dir)})
	}()
	parent := waitForPID(t, dir, "parent")
	child := waitForPID(t, dir, "child")
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(childExitCleanupWait + 5*time.Second):
		t.Fatal("session did not stop after cancellation")
	}
	requireGone(t, parent, "session child")
	require.True(t, processGone(child), "stubborn descendant must stop before the session returns")
}

// A direct child that ignores SIGTERM, like an interactive shell, ends on the
// escalation signal instead of SIGKILL, so it can still run its own exit handling.
func TestRun_DirectChildShutdownEscalatesBeforeKill(t *testing.T) {
	for name, tc := range map[string]struct {
		escalation []os.Signal
		want       syscall.Signal
	}{
		"SIGHUP escalation": {escalation: []os.Signal{syscall.SIGHUP}, want: syscall.SIGHUP},
		"no escalation":     {want: syscall.SIGKILL},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			killAtCleanup(t, dir, "child")
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			spec := helperSpec(t, modeIgnoreTerm, dir, nil)
			spec.ForwardSignals = true
			spec.DirectChild = true
			spec.ShutdownEscalation = tc.escalation
			done := runAsync(ctx, &spec)
			pid := waitForPID(t, dir, "child")

			require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
			result := awaitRun(t, done)

			assert.True(t, result.ShutdownForwarded)
			var exitErr *exec.ExitError
			require.ErrorAs(t, result.Err, &exitErr)
			status, ok := exitErr.Sys().(syscall.WaitStatus)
			require.True(t, ok)
			require.True(t, status.Signaled())
			assert.Equal(t, tc.want, status.Signal())
			requireGone(t, pid, "direct child")
		})
	}
}

func TestRun_ForwardedShutdownKillsDescendantAfterSuccessfulLeader(t *testing.T) {
	dir := t.TempDir()
	killAtCleanup(t, dir, "parent", "child")
	ctx, release := signals.WithShutdownContext(t.Context())
	defer release()
	spec := helperSpec(t, "", dir, nil)
	spec.Args = []string{"-test.run=^TestSuccessfulShutdownLeaderHelper$"}
	spec.Env = append(spec.Env, shutdownHelperDirEnv+"="+dir)
	spec.ForwardSignals = true
	done := runAsync(ctx, &spec)
	parent := waitForPID(t, dir, "parent")
	child := waitForPID(t, dir, "child")

	require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
	result := awaitRun(t, done)

	require.NoError(t, result.Err)
	assert.Equal(t, 0, result.ExitCode)
	assert.True(t, result.ShutdownForwarded)
	assert.True(t, processGone(parent), "the successful leader must be reaped")
	assert.True(t, processGone(child), "the ignoring descendant must stop before Run returns")
}

func TestSuccessfulShutdownLeaderHelper(t *testing.T) {
	if os.Getenv(shutdownHelperDirEnv) == "" {
		return
	}
	received := make(chan os.Signal, 1)
	signal.Notify(received, syscall.SIGTERM)
	defer signal.Stop(received)
	spawnGrandchild(modeStubbornChild, false)
	writePIDFile(os.Getenv(helperPIDDirEnv), "parent")
	select {
	case <-received:
		return
	case <-time.After(pidWait):
		t.Fatal("the leader did not receive shutdown")
	}
}
