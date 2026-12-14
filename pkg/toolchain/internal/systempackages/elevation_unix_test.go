//go:build !windows

package systempackages

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"
)

func TestElevationPromptBeforeNoninteractiveExecution(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CI", "")
	t.Setenv("CALLS", filepath.Join(dir, "calls"))
	fakeManager(t, dir, "sudo", `echo "$*" >> "$CALLS"; exit "${FAIL:-0}"`)
	master, slave, err := pty.Open()
	require.NoError(t, err)
	defer master.Close()
	defer slave.Close()
	stdin, stderr := os.Stdin, os.Stderr
	os.Stdin, os.Stderr = slave, slave
	defer func() { os.Stdin, os.Stderr = stdin, stderr }()
	require.NoError(t, Authorize(t.Context()))
	tx, err := Plan("apt", []Selection{{Name: "jq", Requested: "present"}})
	require.NoError(t, err)
	require.NoError(t, tx.RunWithOutput(t.Context(), nil, true))
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	require.NoError(t, err)
	require.Equal(t, "-v\n-n -- apt-get install -y -- jq\n", string(data))
	t.Setenv("FAIL", "1")
	require.ErrorContains(t, Authorize(t.Context()), "authorized sudo")
	t.Setenv("CI", "true")
	require.NoError(t, Authorize(t.Context()))
	require.ErrorContains(t, tx.RunWithOutput(t.Context(), nil, true), "noninteractive sudo")
}
