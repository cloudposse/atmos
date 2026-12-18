package client

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/schema"
)

func newStatusTestManager(t *testing.T) *mcpclient.Manager {
	t.Helper()
	mgr, err := mcpclient.NewManager(map[string]schema.MCPServerConfig{
		"alpha": {Command: "alpha-server"},
		"beta":  {Command: "beta-server"},
		"gamma": {Command: "gamma-server"},
	})
	require.NoError(t, err)
	return mgr
}

func TestSelectStatusSessions(t *testing.T) {
	t.Parallel()

	t.Run("no names selects every server", func(t *testing.T) {
		t.Parallel()
		sessions, err := selectStatusSessions(newStatusTestManager(t), nil)
		require.NoError(t, err)
		require.Len(t, sessions, 3)
		assert.Equal(t, "alpha", sessions[0].Name())
		assert.Equal(t, "gamma", sessions[2].Name())
	})

	t.Run("names select only those servers, in order, once each", func(t *testing.T) {
		t.Parallel()
		sessions, err := selectStatusSessions(newStatusTestManager(t), []string{"gamma", "alpha", "gamma"})
		require.NoError(t, err)
		require.Len(t, sessions, 2)
		assert.Equal(t, "gamma", sessions[0].Name())
		assert.Equal(t, "alpha", sessions[1].Name())
	})

	t.Run("unknown name is an error", func(t *testing.T) {
		t.Parallel()
		_, err := selectStatusSessions(newStatusTestManager(t), []string{"alpha", "missing"})
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrMCPServerNotFound)
	})
}

func TestStatusCmd_AcceptsServerNames(t *testing.T) {
	assert.Equal(t, "status [name...]", statusCmd.Use)
	require.NotNil(t, statusCmd.Args)
	assert.NoError(t, statusCmd.Args(statusCmd, []string{"alpha", "beta"}))
}

// TestExecuteMCPStatus_UnknownNameFails verifies `atmos mcp status <name>` honors the name:
// a name that is not configured fails instead of printing the status of every server.
func TestExecuteMCPStatus_UnknownNameFails(t *testing.T) {
	isolateUserDirs(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`
mcp:
  servers:
    broken:
      command: "nonexistent-binary-that-does-not-exist-xyz"
`), 0o644))
	t.Chdir(dir)

	err := executeMCPStatus(&cobra.Command{}, []string{"missing"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrMCPServerNotFound)
}

// TestExecuteMCPStatus_NamedServerIsChecked verifies a known name is checked and the command
// completes (a failing server is shown as an error row, not returned as an error).
func TestExecuteMCPStatus_NamedServerIsChecked(t *testing.T) {
	isolateUserDirs(t)
	stderr := setupCapturedUI(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`
mcp:
  servers:
    broken:
      command: "nonexistent-binary-that-does-not-exist-xyz"
    other:
      command: "another-nonexistent-binary-xyz"
`), 0o644))
	t.Chdir(dir)

	require.NoError(t, executeMCPStatus(&cobra.Command{}, []string{"broken"}))
	out := stripANSI(stderr.String())
	assert.Contains(t, out, "broken")
	assert.NotContains(t, out, "other", "only the named server is checked")
}

// TestExecuteMCPStatus_NoServersShowsHintAndProNudge verifies `atmos mcp status` with no
// configured servers succeeds and explains how to add one, and suggests the Atmos Pro preset
// when Atmos Pro is configured.
func TestExecuteMCPStatus_NoServersShowsHintAndProNudge(t *testing.T) {
	isolateUserDirs(t)
	stderr := setupCapturedUI(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`
settings:
  pro:
    workspace_id: "ws-123"
`), 0o644))
	t.Chdir(dir)

	require.NoError(t, executeMCPStatus(&cobra.Command{}, nil))
	out := stripANSI(stderr.String())
	assert.Contains(t, out, "No MCP servers configured")
	assert.Contains(t, out, "atmos mcp add atmos-pro")
}

// TestExecuteMCPStatus_InvalidServerConfigFails verifies an invalid server entry fails the
// command instead of printing a status table.
func TestExecuteMCPStatus_InvalidServerConfigFails(t *testing.T) {
	isolateUserDirs(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`
mcp:
  servers:
    remote:
      type: "http"
`), 0o644))
	t.Chdir(dir)

	err := executeMCPStatus(&cobra.Command{}, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrMCPInvalidTransport, "an http server without a url is rejected")
}

// TestExecuteMCPStatus_UnknownNameWithoutServersFails verifies a named status call fails for
// an unknown name also when no servers are configured, instead of printing the empty hint.
func TestExecuteMCPStatus_UnknownNameWithoutServersFails(t *testing.T) {
	isolateUserDirs(t)
	stderr := setupCapturedUI(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("mcp:\n  enabled: true\n"), 0o644))
	t.Chdir(dir)

	err := executeMCPStatus(&cobra.Command{}, []string{"missing"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrMCPServerNotFound)
	assert.NotContains(t, stripANSI(stderr.String()), "No MCP servers configured")
}

// isolateUserDirs points HOME and the XDG base directories at temporary directories, so a
// test never reads or writes the real user configuration.
func isolateUserDirs(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	// The system configuration directory on Windows.
	t.Setenv("LOCALAPPDATA", t.TempDir())
	// Settings that select another configuration than the test's.
	for _, name := range []string{"ATMOS_CONFIG", "ATMOS_CONFIG_PATH", "ATMOS_CLI_CONFIG_PATH", "ATMOS_BASE_PATH", "ATMOS_PROFILE"} {
		t.Setenv(name, "")
	}
	// homedir.Dir caches the first home directory it detects: drop it so configuration loading
	// sees the temporary HOME, and again afterwards so later tests do not keep the deleted path.
	homedir.Reset()
	t.Cleanup(homedir.Reset)
}
