package systempackages

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	atmosio "github.com/cloudposse/atmos/pkg/io"
)

func TestPlan(t *testing.T) {
	for _, tc := range []struct {
		manager, pin, command string
		args                  []string
	}{
		{"apt", "1.7.1-3", "apt-get", []string{"install", "-y", "--", "jq=1.7.1-3", "libssl-dev"}},
		{"apk", "1.7.1-r0", "apk", []string{"add", "--", "jq=1.7.1-r0", "libssl-dev"}},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			jq := Selection{Name: "jq", Requested: "1.7.1", Pin: tc.pin}
			tx, err := Plan(tc.manager, []Selection{
				jq,
				{Name: "curl", Requested: "present", Satisfied: true},
				{Name: "libssl-dev", Requested: "present"},
				jq,
			})
			require.NoError(t, err)
			command, args := tx.Command()
			require.Equal(t, tc.command, command)
			require.Equal(t, tc.args, args)
			require.Equal(t, "Installing jq@1.7.1, libssl-dev ("+tc.manager+")", tx.ProgressLine())
		})
	}
}

func TestInvalidPlan(t *testing.T) {
	for _, entries := range [][]Selection{
		{{Name: "--allow-unauthenticated", Requested: "present"}},
		{{Name: "curl-", Requested: "present"}},
		{{Name: "curl", Requested: "1.2"}},
		{{Name: "curl", Requested: "1.2", Pin: "1.2 extra"}},
		{{Name: "jq", Requested: "1", Pin: "1"}, {Name: "jq", Requested: "2", Pin: "2"}},
	} {
		tx, err := Plan("apt", entries)
		require.ErrorIs(t, err, errInvalidTransaction)
		require.Nil(t, tx)
	}
}

func TestNothingPending(t *testing.T) {
	tx, err := Plan("apk", []Selection{{Name: "jq", Requested: "present", Satisfied: true}})
	require.NoError(t, err)
	require.Empty(t, tx.ProgressLine())
	command, args := tx.Command()
	require.Empty(t, command)
	require.Empty(t, args)
	t.Setenv("PATH", t.TempDir())
	require.NoError(t, tx.Run(context.Background()))
}

// A fake manager records its arguments and writes to both process streams.
// No package database or external program is required.
func TestRunBatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake apt executable uses a POSIX shell")
	}
	dir := t.TempDir()
	program := `#!/bin/sh
printf '%s\n' "$@" >> "$INVOCATIONS"
printf 'manager stdout\n'
printf '\033[31mmanager stderr\033[0m %s\n' "$TEST_SECRET" >&2
exit "$STATUS"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "apt-get"), []byte(program), 0o700))
	t.Setenv("PATH", dir)
	t.Setenv("INVOCATIONS", filepath.Join(dir, "args"))
	t.Setenv("STATUS", "0")
	t.Setenv("TEST_SECRET", "transaction-test-secret")
	atmosio.RegisterSensitiveText(os.Getenv("TEST_SECRET"))
	tx, err := Plan("apt", []Selection{{Name: "jq", Requested: "present"}, {Name: "curl", Requested: "present"}})
	require.NoError(t, err)
	require.NoError(t, tx.Run(context.Background()))
	got, err := os.ReadFile(os.Getenv("INVOCATIONS"))
	require.NoError(t, err)
	require.Equal(t, "install\n-y\n--\njq\ncurl\n", string(got))
	t.Setenv("STATUS", "17")
	err = tx.Run(context.Background())
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 17, exitErr.ExitCode())
	require.ErrorContains(t, err, "manager stdout")
	require.ErrorContains(t, err, "manager stderr")
	require.NotContains(t, err.Error(), "\x1b")
	require.NotContains(t, err.Error(), os.Getenv("TEST_SECRET"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, tx.Run(ctx), context.Canceled)
}

func TestTailKeepsRecentDiagnostics(t *testing.T) {
	var tail diagnosticTail
	_, _ = tail.Write([]byte(strings.Repeat("a", diagnosticLimit+1)))
	_, _ = tail.Write([]byte("last line\n"))
	require.Len(t, tail.data, diagnosticLimit)
	require.Contains(t, tail.message(), "[earlier output truncated]")
	require.True(t, strings.HasSuffix(tail.message(), "last line"))
}
