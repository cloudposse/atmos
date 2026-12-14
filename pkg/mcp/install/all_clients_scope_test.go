package install

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// userScopeOnlyClients returns the clients that have no project-scope config, sorted.
func userScopeOnlyClients() []string {
	clients := make([]string, 0, len(globalOnlyClients))
	for client := range globalOnlyClients {
		clients = append(clients, client)
	}
	sort.Strings(clients)
	return clients
}

// TestInstall_AllClientsProjectScopeSkipsUserOnlyClients verifies --all-clients at project
// scope installs into every client that has a project config and skips (and reports) the
// clients that only support user scope, instead of failing on the first of them.
func TestInstall_AllClientsProjectScopeSkipsUserOnlyClients(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	home := t.TempDir()
	installer, err := New(
		WithBasePath(base),
		WithHomeDir(home),
		WithScope(ScopeProject),
		WithAllClients(true),
	)
	require.NoError(t, err)

	result, err := installer.Install(map[string]schema.MCPServerConfig{"test": {Command: "echo"}})
	require.NoError(t, err)

	skipped := userScopeOnlyClients()
	assert.Equal(t, skipped, result.SkippedClients)
	require.NotEmpty(t, result.SkippedClients)
	assert.Equal(t, ClientAntigravity, result.SkippedClients[0])
	assert.Equal(t, ClientWindsurf, result.SkippedClients[len(result.SkippedClients)-1])

	_, err = os.Stat(filepath.Join(base, ".mcp.json"))
	require.NoError(t, err, "claude-code project config is written")
	assert.Contains(t, result.AddedServers, ClientClaudeCode+":test")
	for _, client := range skipped {
		assert.NotContains(t, result.AddedServers, client+":test")
	}
	_, err = os.Stat(filepath.Join(home, ".codeium"))
	assert.True(t, os.IsNotExist(err), "no user-scope file is written at project scope")
}

// TestUninstall_AllClientsProjectScopeSkipsUserOnlyClients is the Uninstall counterpart.
func TestUninstall_AllClientsProjectScopeSkipsUserOnlyClients(t *testing.T) {
	t.Parallel()

	installer, err := New(
		WithBasePath(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithScope(ScopeProject),
		WithAllClients(true),
	)
	require.NoError(t, err)

	result, err := installer.Uninstall([]string{"test"})
	require.NoError(t, err)
	assert.Equal(t, userScopeOnlyClients(), result.SkippedClients)
}

// TestInstall_ExplicitUserOnlyClientAtProjectScopeStillFails verifies an explicitly named
// user-scope-only client is not skipped silently: the error tells the user to pass --scope user.
func TestInstall_ExplicitUserOnlyClientAtProjectScopeStillFails(t *testing.T) {
	t.Parallel()

	installer, err := New(
		WithBasePath(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithScope(ScopeProject),
		WithClients([]string{ClientClaudeDesktop}),
	)
	require.NoError(t, err)

	_, err = installer.Install(map[string]schema.MCPServerConfig{"test": {Command: "echo"}})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUnsupportedScope)
}

// TestInstall_AllClientsUserScopeSkipsNothing verifies nothing is skipped at user scope.
func TestInstall_AllClientsUserScopeSkipsNothing(t *testing.T) {
	t.Parallel()

	installer, err := New(
		WithBasePath(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithScope(ScopeUser),
		WithAllClients(true),
		WithDryRun(true),
	)
	require.NoError(t, err)

	result, err := installer.Install(map[string]schema.MCPServerConfig{"test": {Command: "echo"}})
	require.NoError(t, err)
	assert.Empty(t, result.SkippedClients)
}
