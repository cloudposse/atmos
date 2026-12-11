package testhelpers

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const fixtureExecutableMode = 0o700

var fixtureWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// WritePathCommand installs a fixture that prints a single identifying word.
func WritePathCommand(t *testing.T, dir, name, word string) {
	t.Helper()
	require.Regexp(t, fixtureWord, name)
	require.Regexp(t, fixtureWord, word)
	script := "#!/bin/sh\necho " + word + "\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		script = "@echo " + word + "\r\n"
	}
	// #nosec G306 -- the child executes this owner-only script in the test's temporary directory.
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(script), fixtureExecutableMode))
}

// RunPathCommand lets a child shell resolve a fixture command on the supplied PATH.
func RunPathCommand(t *testing.T, path, name string) string {
	t.Helper()
	require.Regexp(t, fixtureWord, name)
	shell, args := "/bin/sh", []string{"-c", name}
	if runtime.GOOS == "windows" {
		root, ok := os.LookupEnv("SystemRoot")
		require.True(t, ok)
		shell, args = filepath.Join(root, "System32", "cmd.exe"), []string{"/d", "/c", name}
	}
	// #nosec G702 -- the test invokes the OS shell with a validated single-word fixture name.
	cmd := exec.CommandContext(t.Context(), shell, args...)
	cmd.Env = append(os.Environ(), "PATH="+path)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}
