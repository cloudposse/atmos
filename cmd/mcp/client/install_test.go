package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	mcpinstall "github.com/cloudposse/atmos/pkg/mcp/install"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestInstallCmd_Registration(t *testing.T) {
	assert.Equal(t, "install [server-name...]", installCmd.Use)
	assert.NotEmpty(t, installCmd.Short)
	assert.NotEmpty(t, installCmd.Long)
	assert.NotNil(t, installCmd.RunE)

	for _, name := range []string{"client", "all-clients", "scope", "global", "yes", "dry-run", "force", "gitignore"} {
		assert.NotNil(t, installCmd.Flags().Lookup(name), "expected %s flag", name)
	}
}

func TestResolveInstallScope(t *testing.T) {
	t.Run("explicit global flag selects user scope", func(t *testing.T) {
		cmd := newMCPInstallTestCmd(t)
		require.NoError(t, cmd.Flags().Set("global", "true"))
		v := viper.New()
		v.Set("scope", mcpinstall.ScopeProject)
		v.Set("global", true)

		scope, err := resolveInstallScope(cmd, v)
		require.NoError(t, err)
		assert.Equal(t, mcpinstall.ScopeUser, scope)
	})

	t.Run("explicit global flag set to false keeps configured scope", func(t *testing.T) {
		cmd := newMCPInstallTestCmd(t)
		require.NoError(t, cmd.Flags().Set("global", "false"))
		v := viper.New()
		v.Set("scope", mcpinstall.ScopeProject)
		v.Set("global", false)

		scope, err := resolveInstallScope(cmd, v)
		require.NoError(t, err)
		assert.Equal(t, mcpinstall.ScopeProject, scope)
	})

	t.Run("explicit scope beats global from env", func(t *testing.T) {
		cmd := newMCPInstallTestCmd(t)
		require.NoError(t, cmd.Flags().Set("scope", mcpinstall.ScopeProject))
		v := viper.New()
		v.Set("scope", mcpinstall.ScopeProject)
		v.Set("global", true)

		scope, err := resolveInstallScope(cmd, v)
		require.NoError(t, err)
		assert.Equal(t, mcpinstall.ScopeProject, scope)
	})

	t.Run("neither flag set and yes skips prompt, defaults to configured scope", func(t *testing.T) {
		cmd := newMCPInstallTestCmd(t)
		v := viper.New()
		v.Set("scope", mcpinstall.ScopeProject)
		v.Set(yesFlag, true)

		scope, err := resolveInstallScope(cmd, v)
		require.NoError(t, err)
		assert.Equal(t, mcpinstall.ScopeProject, scope)
	})

	t.Run("neither flag set and no yes still doesn't hang in a non-TTY test environment", func(t *testing.T) {
		// This test environment has no real TTY attached to stdin, so
		// term.IsTTYSupportForStdin() is false and the non-interactive
		// branch is taken even without --yes. If that assumption ever
		// stops holding here, this test would hang waiting on the
		// interactive form -- in which case it should set yesFlag
		// explicitly like the case above.
		cmd := newMCPInstallTestCmd(t)
		v := viper.New()
		v.Set("scope", mcpinstall.ScopeUser)

		scope, err := resolveInstallScope(cmd, v)
		require.NoError(t, err)
		assert.Equal(t, mcpinstall.ScopeUser, scope)
	})
}

// TestMCPConflictHandlerYesOverwrites verifies --yes accepts the overwrite prompt, as
// `atmos mcp add --yes` does.
func TestMCPConflictHandlerYesOverwrites(t *testing.T) {
	overwrite, err := mcpConflictHandler(true)(mcpinstall.Target{}, "atmos-pro")
	require.NoError(t, err)
	assert.True(t, overwrite)
}

func TestInstallServersYesOverwritesExistingServer(t *testing.T) {
	isolateUserDirs(t)
	base := t.TempDir()
	path := filepath.Join(base, ".mcp.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"mcpServers":{"test":{"command":"old"}}}`), 0o600))

	err := installServers(&schema.AtmosConfiguration{BasePath: base}, map[string]schema.MCPServerConfig{
		"test": {Command: "new"},
	}, installCommandOptions{
		clients: []string{mcpinstall.ClientClaudeCode},
		scope:   mcpinstall.ScopeProject,
		yes:     true,
	})
	require.NoError(t, err)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"new"`)
	assert.NotContains(t, string(data), `"old"`)
}

// TestInstallServersAllClientsProjectScopeSkipsUserOnlyClients verifies --all-clients at
// project scope succeeds and writes the project configs instead of failing on the first
// client that only supports user scope.
func TestInstallServersAllClientsProjectScopeSkipsUserOnlyClients(t *testing.T) {
	isolateUserDirs(t)
	base := t.TempDir()

	err := installServers(&schema.AtmosConfiguration{BasePath: base}, map[string]schema.MCPServerConfig{
		"test": {Command: "echo"},
	}, installCommandOptions{
		clients:    append([]string(nil), mcpinstall.SupportedClients...),
		scope:      mcpinstall.ScopeProject,
		allClients: true,
		yes:        true,
	})
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(base, ".mcp.json"))
	require.NoError(t, err, "the claude-code project config is written")
	_, err = os.Stat(filepath.Join(base, ".cursor", "mcp.json"))
	require.NoError(t, err, "the cursor project config is written")
}

func TestReportSkippedClients(t *testing.T) {
	stderr := setupCapturedUI(t)

	reportSkippedClients(nil)
	assert.Empty(t, stderr.String())

	reportSkippedClients([]string{mcpinstall.ClientClaudeDesktop, mcpinstall.ClientWindsurf})
	out := stripANSI(stderr.String())
	assert.Contains(t, out, "claude-desktop, windsurf")
	assert.Contains(t, out, "--scope user")
}

func TestWithUserScopeCwd(t *testing.T) {
	abs, err := filepath.Abs("testdata-project")
	require.NoError(t, err)

	tests := []struct {
		name    string
		servers map[string]schema.MCPServerConfig
		wantCwd map[string]string
	}{
		{
			name: "stdio server without cwd gets project abs path",
			servers: map[string]schema.MCPServerConfig{
				"self": {Command: "atmos", Args: []string{"mcp", "start"}},
			},
			wantCwd: map[string]string{"self": abs},
		},
		{
			name: "stdio server with explicit cwd is left alone",
			servers: map[string]schema.MCPServerConfig{
				"self": {Command: "atmos", Args: []string{"mcp", "start"}, Cwd: "/already/set"},
			},
			wantCwd: map[string]string{"self": "/already/set"},
		},
		{
			name: "http server never gets a cwd",
			servers: map[string]schema.MCPServerConfig{
				"atmos-pro": {Type: schema.MCPTransportHTTP, URL: "https://atmos-pro.com/mcp"},
			},
			wantCwd: map[string]string{"atmos-pro": ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := withUserScopeCwd(tt.servers, "testdata-project")
			for name, wantCwd := range tt.wantCwd {
				assert.Equal(t, wantCwd, result[name].Cwd, "server %s", name)
			}
		})
	}
}

func newMCPInstallTestCmd(t *testing.T) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "install"}
	installParser.RegisterFlags(cmd)
	return cmd
}

func TestResolveInstallClients_AutoNoFallbackWhenNothingDetected(t *testing.T) {
	base := t.TempDir()
	v := viper.New()
	v.Set(yesFlag, true)

	clients, err := resolveInstallClients(&schema.AtmosConfiguration{BasePath: base}, mcpinstall.ScopeProject, v)
	require.NoError(t, err)
	assert.Empty(t, clients, "auto mode must not fall back to installing into every supported client")
}

func TestResolveInstallClients_AutoUsesExactlyWhatWasDetected(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, ".cursor"), 0o755))
	v := viper.New()
	v.Set(yesFlag, true)

	clients, err := resolveInstallClients(&schema.AtmosConfiguration{BasePath: base}, mcpinstall.ScopeProject, v)
	require.NoError(t, err)
	assert.Equal(t, []string{mcpinstall.ClientCursor}, clients)
}

func TestResolveInstallClients_ExplicitClientBypassesDetection(t *testing.T) {
	base := t.TempDir()
	v := viper.New()
	v.Set(yesFlag, true)
	v.Set("client", []string{"vscode"})

	clients, err := resolveInstallClients(&schema.AtmosConfiguration{BasePath: base}, mcpinstall.ScopeProject, v)
	require.NoError(t, err)
	assert.Equal(t, []string{"vscode"}, clients)
}

func TestResolveInstallClients_AllClientsBypassesDetectionEvenWhenEmpty(t *testing.T) {
	base := t.TempDir()
	v := viper.New()
	v.Set(yesFlag, true)
	v.Set("all-clients", true)

	clients, err := resolveInstallClients(&schema.AtmosConfiguration{BasePath: base}, mcpinstall.ScopeProject, v)
	require.NoError(t, err)
	assert.ElementsMatch(t, mcpinstall.SupportedClients, clients)
}

// TestWrittenServers verifies only servers added or updated in some client are reported as
// written: a server whose overwrite was declined everywhere is left out.
func TestWrittenServers(t *testing.T) {
	servers := map[string]schema.MCPServerConfig{
		"public":   {Command: "public-server"},
		"secret":   {Command: "secret-server", Env: map[string]string{"API_KEY": "plain-value"}},
		"existing": {Command: "existing-server"},
	}
	result := &mcpinstall.Result{
		AddedServers:   []string{mcpinstall.ClientClaudeCode + ":public"},
		UpdatedServers: []string{mcpinstall.ClientCursor + ":existing"},
		SkippedServers: []string{mcpinstall.ClientClaudeCode + ":secret"},
		WrittenServers: []string{mcpinstall.ClientClaudeCode + ":public", mcpinstall.ClientCursor + ":existing", "malformed-entry"},
	}

	written := writtenServers(result, servers)
	assert.Equal(t, map[string]schema.MCPServerConfig{
		"public":   servers["public"],
		"existing": servers["existing"],
	}, written)
	assert.Empty(t, writtenServers(&mcpinstall.Result{}, servers))
}

// TestInstallServers_ClearTextSecretWarningOnlyForRealWrites verifies the clear-text secret
// warning is shown after a project install writes a secret, and not for a dry run.
func TestInstallServers_ClearTextSecretWarningOnlyForRealWrites(t *testing.T) {
	servers := map[string]schema.MCPServerConfig{
		"secret": {Command: "secret-server", Env: map[string]string{"API_KEY": "plain-value"}},
	}
	for _, dryRun := range []bool{true, false} {
		isolateUserDirs(t)
		stderr := setupCapturedUI(t)
		base := t.TempDir()

		err := installServers(&schema.AtmosConfiguration{BasePath: base}, servers, installCommandOptions{
			clients: []string{mcpinstall.ClientClaudeCode},
			scope:   mcpinstall.ScopeProject,
			dryRun:  dryRun,
		})
		require.NoError(t, err)

		out := stripANSI(stderr.String())
		if dryRun {
			assert.NotContains(t, out, "clear text", "a dry run writes nothing")
			assert.NoFileExists(t, filepath.Join(base, ".mcp.json"))
		} else {
			assert.Contains(t, out, "secret env API_KEY")
			assert.FileExists(t, filepath.Join(base, ".mcp.json"))
		}
	}
}

// TestInstallServers_WarnsForWrittenConfigsWhenLaterClientFails verifies the clear-text
// secret warning still covers a config that was written when a later client fails.
func TestInstallServers_WarnsForWrittenConfigsWhenLaterClientFails(t *testing.T) {
	isolateUserDirs(t)
	stderr := setupCapturedUI(t)
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, ".cursor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, ".cursor", "mcp.json"), []byte("{not json"), 0o600))

	err := installServers(&schema.AtmosConfiguration{BasePath: base}, map[string]schema.MCPServerConfig{
		"secret": {Command: "secret-server", Env: map[string]string{"API_KEY": "plain-value"}},
	}, installCommandOptions{
		clients: []string{mcpinstall.ClientClaudeCode, mcpinstall.ClientCursor},
		scope:   mcpinstall.ScopeProject,
	})
	require.Error(t, err, "the malformed Cursor config fails the install")
	assert.FileExists(t, filepath.Join(base, ".mcp.json"), "the Claude Code config was written first")
	assert.Contains(t, stripANSI(stderr.String()), "secret env API_KEY")
}

// TestExecuteMCPExport_PreservesEnvKeyCase verifies env keys keep their spelling from
// atmos.yaml through export, including names that differ only in case.
func TestExecuteMCPExport_PreservesEnvKeyCase(t *testing.T) {
	isolateUserDirs(t)
	tempDir := writeMinimalAtmosYAMLForExport(t, `    demo:
      command: demo-server
      env:
        TOKEN_MODE: upper
        token_mode: lower
        MixedCase: mixed
`)

	outputPath := filepath.Join(tempDir, "exported.mcp.json")
	require.NoError(t, executeMCPExport(newExportTestCmd(t, outputPath), nil))

	data, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	var parsed mcpclient.MCPJSONConfig
	require.NoError(t, json.Unmarshal(data, &parsed))

	env := parsed.MCPServers["demo"].Env
	assert.Equal(t, map[string]string{
		"TOKEN_MODE": "upper",
		"token_mode": "lower",
		"MixedCase":  "mixed",
	}, env)
}

// TestExecuteMCPExport_ClearTextSecretStillExported verifies export keeps writing the resolved
// value (the client needs it) and completes when a value looks like a secret; the warning is
// shown on the UI channel.
func TestExecuteMCPExport_ClearTextSecretStillExported(t *testing.T) {
	isolateUserDirs(t)
	tempDir := writeMinimalAtmosYAMLForExport(t, `    demo:
      command: demo-server
      env:
        API_KEY: abc123
`)

	outputPath := filepath.Join(tempDir, "exported.mcp.json")
	require.NoError(t, executeMCPExport(newExportTestCmd(t, outputPath), nil))

	data, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"API_KEY": "abc123"`)
}

func TestWarnClearTextSecrets(t *testing.T) {
	stderr := setupCapturedUI(t)

	warnClearTextSecrets("out.json", nil)
	assert.Empty(t, stderr.String(), "no warning without secrets")

	warnClearTextSecrets("out.json", &mcpclient.MCPJSONConfig{MCPServers: map[string]mcpclient.MCPJSONServer{
		"demo": {Env: map[string]string{"API_KEY": "abc123", "AWS_REGION": "us-east-1"}},
	}})
	out := stripANSI(stderr.String())
	assert.Contains(t, out, "out.json")
	assert.Contains(t, out, "demo env API_KEY")
	assert.NotContains(t, out, "AWS_REGION")
	assert.NotContains(t, out, "abc123", "the warning never prints the value itself")
}
