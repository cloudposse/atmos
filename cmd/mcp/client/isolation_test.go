package client

import (
	"testing"

	"github.com/cloudposse/atmos/pkg/config/homedir"
)

// isolateUserDirs points HOME and the XDG base directories at temporary directories, so a
// test never reads or writes the real user configuration.
func isolateUserDirs(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	// homedir.Dir caches the first home directory it detects: drop it so configuration loading
	// sees the temporary HOME, and again afterwards so later tests do not keep the deleted path.
	homedir.Reset()
	t.Cleanup(homedir.Reset)
}
