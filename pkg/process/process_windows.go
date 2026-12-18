//go:build windows

package process

import (
	"os"
	"os/exec"
)

// enableProcessGroup is a no-op on Windows: process groups are not used, so
// only the direct child is terminated on cancellation.
func enableProcessGroup(_ *exec.Cmd) bool {
	return false
}

func (g *childGroup) cancelSignal(_ os.Signal) (bool, error) {
	err := g.cmd.Process.Kill()
	return err == nil, err
}
