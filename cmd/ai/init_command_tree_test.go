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
