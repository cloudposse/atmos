//go:build !windows

package shell

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A scoped shell receives SIGHUP after the ignored SIGTERM, matching the interactive supervisor.
func TestShellEscalationFollowsSIGTERMWithSIGHUP(t *testing.T) {
	assert.Equal(t, []os.Signal{syscall.SIGHUP}, shellEscalation())
}
