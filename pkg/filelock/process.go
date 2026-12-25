package filelock

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"time"
)

// A single process record with a numeric descriptor. Accept only safe display
// names and never request command arguments, paths or environment variables.
var lockProcessRecord = regexp.MustCompile(`^p([1-9][0-9]*)\nc([a-zA-Z0-9_.+-]+)\nu([0-9]+)\n(?:L([a-zA-Z0-9_.@-]+)\n)?f[0-9]+\nl([WR ])\n$`)

func describeLockProcess(output []byte) string {
	fields := lockProcessRecord.FindSubmatch(output)
	if fields == nil {
		return ""
	}
	owner := "user " + string(fields[4])
	if len(fields[4]) == 0 {
		owner = "UID " + string(fields[3])
	}
	// Darwin reports a blank lock field even for an exclusive flock. An
	// open descriptor alone does not prove that this process owns the lock.
	label := "File open by"
	if string(fields[5]) != " " {
		label = "Lock held by"
	}
	return fmt.Sprintf("%s %s (PID %s, %s).", label, fields[2], fields[1], owner)
}

// lockProcess is best effort. Never run a workspace-provided executable or
// let an unavailable diagnostic change the original contention error.
func lockProcess(ctx context.Context, path string) string {
	var tool string
	switch runtime.GOOS {
	case "darwin":
		tool = "/usr/sbin/lsof"
	case "linux":
		tool = "/usr/bin/lsof"
	default:
		return ""
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, tool, "-nP", "-FpcuLfl", "--", path)
	cmd.Env = []string{"LC_ALL=C"}
	const lockProbeWaitDelay = 100 * time.Millisecond
	cmd.WaitDelay = lockProbeWaitDelay
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		return ""
	}
	return describeLockProcess(output)
}
