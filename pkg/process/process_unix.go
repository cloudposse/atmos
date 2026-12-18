//go:build !windows

package process

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// enableProcessGroup makes cmd the leader of a new process group and installs
// a cancellation hook that terminates the whole group: SIGTERM first, then
// SIGKILL to surviving group members after childShutdownGrace. Cancellation waits
// for cleanup, so an exiting group leader cannot cancel its descendants' cleanup.
// It reports true when the group was configured.
func enableProcessGroup(cmd *exec.Cmd) bool {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// A PTY-backed command already calls Setsid, which cannot be combined with
	// Setpgid.
	if cmd.SysProcAttr.Setsid || cmd.SysProcAttr.Setctty {
		return false
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		pid := cmd.Process.Pid
		err := syscall.Kill(-pid, syscall.SIGTERM)
		switch {
		case err == nil:
			finishChildCancellation(pid, true)
			return nil
		case errors.Is(err, syscall.ESRCH):
			return os.ErrProcessDone
		default:
			return cmd.Process.Kill()
		}
	}
	return true
}

// signalChild sends sig to the child's process group (grouped) or to the
// child process alone.
func signalChild(pid int, grouped bool, sig syscall.Signal) error {
	if grouped {
		return syscall.Kill(-pid, sig)
	}
	return syscall.Kill(pid, sig)
}

func killChild(pid int, grouped bool) error {
	return signalChild(pid, grouped, syscall.SIGKILL)
}

// childAlive reports whether the child (or, for a group, any member) still exists.
func childAlive(pid int, grouped bool) bool {
	if grouped {
		return processGroupAlive(pid)
	}
	return signalChild(pid, false, 0) == nil
}

// finishChildCancellation gives the signalled child/group time to exit before killing
// survivors. It returns as soon as the group disappears and leaves no delayed
// signal behind after Cmd.Wait completes. Unix group signaling uses numeric PGIDs;
// probing and signaling a group cannot provide an atomic identity guarantee. The leader may exit before children
// that ignore SIGTERM, so its Wait result cannot decide whether cleanup is done.
func finishChildCancellation(pid int, grouped bool) {
	if waitForChild(pid, grouped) {
		return
	}
	_ = killChild(pid, grouped)
	// SIGKILL delivery is asynchronous. Allow survivors to exit before releasing
	// the runner result, but bound the wait for zombies awaiting an external reaper.
	waitForChild(pid, grouped)
}

// waitForChild reports whether the child/group disappears within the grace period.
func waitForChild(pid int, grouped bool) bool {
	deadline := time.Now().Add(childShutdownGrace)
	for childAlive(pid, grouped) {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(childPollInterval)
	}
	return true
}

// waitForDirectChild uses os.Process's completed-state and signal synchronization,
// so reaping and PID reuse cannot redirect a later probe or kill to another child.
func waitForDirectChild(child *os.Process) bool {
	deadline := time.Now().Add(childShutdownGrace)
	for child.Signal(syscall.Signal(0)) == nil {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(childPollInterval)
	}
	return true
}

// finishDirectChildCancellation sends each escalation signal to a surviving child,
// childShutdownGrace apart, and kills it only when it outlives all of them.
func finishDirectChildCancellation(child *os.Process, escalation []os.Signal) {
	if waitForDirectChild(child) {
		return
	}
	for _, sig := range escalation {
		if child.Signal(sig) != nil || waitForDirectChild(child) {
			return
		}
	}
	_ = child.Kill()
	waitForDirectChild(child)
}

// cancelSignal forwards shutdown to the child or process group, avoids duplicate terminal interrupts, and
// waits for bounded cleanup.
func (g *childGroup) cancelSignal(sig os.Signal) (bool, error) {
	value, ok := sig.(syscall.Signal)
	if !ok {
		err := g.cmd.Process.Kill()
		return err == nil, err
	}
	// Process.Signal observes os.Process's completed state, unlike raw group
	// signaling, which can still succeed for descendants after the leader exits.
	childRunning := g.cmd.Process.Signal(syscall.Signal(0)) == nil
	pid := g.cmd.Process.Pid
	if err := g.forwardSignal(value); err != nil {
		if errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrProcessDone) {
			return false, os.ErrProcessDone
		}
		killErr := g.cmd.Process.Kill()
		return killErr == nil, killErr
	}
	if g.grouped {
		finishChildCancellation(pid, true)
	} else {
		finishDirectChildCancellation(g.cmd.Process, g.escalation)
	}
	return childRunning, nil
}

// forwardSignal avoids a second interrupt when the foreground terminal delivers Ctrl-C.
func (g *childGroup) forwardSignal(value syscall.Signal) error {
	child := g.cmd.Process
	if g.grouped {
		return signalChild(child.Pid, true, value)
	}
	if value == syscall.SIGINT && childSharesForegroundTerminal(g.cmd.Stdin, child.Pid) {
		return nil
	}
	return child.Signal(value)
}

// childSharesForegroundTerminal checks whether the terminal sends Ctrl-C to
// the child. A detached PTY or the parent's process group alone is not enough.
func childSharesForegroundTerminal(input io.Reader, pid int) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	foreground, err := unix.IoctlGetInt(int(file.Fd()), unix.TIOCGPGRP)
	if err != nil {
		return false
	}
	group, err := unix.Getpgid(pid)
	return err == nil && foreground == group
}
