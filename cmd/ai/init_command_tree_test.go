package ai

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestInitializeAIToolsAndExecutor_CommandTreeToolsWork checks that the command tree tools
// registered for atmos ai chat/ask/exec can run: initialization must inject the command tree
// provider, as atmos mcp start does.
func TestInitializeAIToolsAndExecutor_CommandTreeToolsWork(t *testing.T) {
	isolateUserDirs(t)

	// The provider is process-global; start without one so the test proves the wiring.
	atmosTools.SetCommandTreeProvider(nil)
	t.Cleanup(func() { atmosTools.SetCommandTreeProvider(nil) })

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: t.TempDir(),
		AI: schema.AISettings{
			Tools: schema.AIToolSettings{Enabled: true},
		},
	}

	toolsResult, err := initializeAIToolsAndExecutor(atmosConfig, nil, "")
	require.NoError(t, err)

	listTool, err := toolsResult.Registry.Get("atmos_list_commands")
	require.NoError(t, err)
	result, err := listTool.Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "ai", "the ai command registered by this package should be listed")

	helpTool, err := toolsResult.Registry.Get("atmos_command_help")
	require.NoError(t, err)
	result, err = helpTool.Execute(context.Background(), map[string]interface{}{"command": "ai"})
	require.NoError(t, err)
	assert.True(t, result.Success)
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
}
