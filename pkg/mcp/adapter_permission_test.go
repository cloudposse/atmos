package mcp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/schema"
)

// newPermissionServer builds an MCP server whose executor uses the non-interactive checker
// for the given tool settings, with one registered mock tool that reports whether it ran.
func newPermissionServer(t *testing.T, settings *schema.AIToolSettings) (*Server, *bool) {
	t.Helper()
	ran := false
	registry := tools.NewRegistry()
	require.NoError(t, registry.Register(&mockTool{
		name:        "test_tool",
		description: "A test tool",
		executeFunc: func(context.Context, map[string]interface{}) (*tools.Result, error) {
			ran = true
			return &tools.Result{Success: true, Output: "ran"}, nil
		},
	}))

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: filepath.Join(t.TempDir(), "base"),
		AI:       schema.AISettings{Tools: *settings},
	}
	checker, err := permission.NewFromConfig(atmosConfig, permission.WithNonInteractive(), permission.WithDefaultMode(permission.ModeAllow))
	require.NoError(t, err)

	executor := tools.NewExecutor(registry, checker, tools.DefaultTimeout)
	return NewServer(NewAdapter(registry, executor)), &ran
}

// callText joins the text contents of an MCP tool result.
func callText(t *testing.T, result *mcpsdk.CallToolResult) string {
	t.Helper()
	var parts []string
	for _, content := range result.Content {
		text, ok := content.(*mcpsdk.TextContent)
		require.True(t, ok)
		parts = append(parts, text.Text)
	}
	return strings.Join(parts, "\n")
}

func TestAdapter_ExecuteTool_BlockedToolIsErrorResult(t *testing.T) {
	server, ran := newPermissionServer(t, &schema.AIToolSettings{Blocked: []string{"test_tool"}})

	result, err := server.adapter.ExecuteTool(context.Background(), "test_tool", nil)
	require.NoError(t, err, "a refused call is a tool result, not a server error")
	require.NotNil(t, result)
	assert.False(t, result.Success)
	require.ErrorIs(t, result.Error, errUtils.ErrAIToolBlocked)

	callResult, err := server.handleToolCall(context.Background(), "test_tool", nil)
	require.NoError(t, err)
	assert.True(t, callResult.IsError)
	assert.Contains(t, callText(t, callResult), "tool is blocked")
	assert.False(t, *ran)
}

func TestAdapter_ExecuteTool_RefusalCarriesHint(t *testing.T) {
	server, ran := newPermissionServer(t, &schema.AIToolSettings{Restricted: []string{"test_tool"}})

	callResult, err := server.handleToolCall(context.Background(), "test_tool", nil)

	require.NoError(t, err)
	assert.True(t, callResult.IsError)
	text := callText(t, callResult)
	assert.Contains(t, text, "ai.tools.allowed", "the client should see how to let the tool run")
	assert.False(t, *ran)
}

func TestAdapter_ExecuteTool_AllowedCallHasNoHint(t *testing.T) {
	server, ran := newPermissionServer(t, &schema.AIToolSettings{})

	callResult, err := server.handleToolCall(context.Background(), "test_tool", nil)

	require.NoError(t, err)
	assert.False(t, callResult.IsError)
	assert.Equal(t, "ran", callText(t, callResult))
	assert.True(t, *ran)
}
