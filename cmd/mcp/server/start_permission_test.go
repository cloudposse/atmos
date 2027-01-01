package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/schema"
)

// approvalTool is a tool that needs approval and records whether it ran.
type approvalTool struct {
	name       string
	restricted bool
	ran        bool
}

func (a *approvalTool) Name() string                  { return a.name }
func (a *approvalTool) Description() string           { return "test tool that needs approval" }
func (a *approvalTool) Parameters() []tools.Parameter { return nil }
func (a *approvalTool) RequiresPermission() bool      { return true }
func (a *approvalTool) IsRestricted() bool            { return a.restricted }
func (a *approvalTool) Execute(context.Context, map[string]interface{}) (*tools.Result, error) {
	a.ran = true
	return &tools.Result{Success: true, Output: "ran"}, nil
}

// mcpPermissionConfig builds a configuration with the given tool settings and a temp base path.
func mcpPermissionConfig(t *testing.T, settings *schema.AIToolSettings) *schema.AtmosConfiguration {
	t.Helper()
	settings.Enabled = true
	return &schema.AtmosConfiguration{
		BasePath: filepath.Join(t.TempDir(), "base"),
		AI:       schema.AISettings{Enabled: true, Tools: *settings},
	}
}

// initMCPExecutor runs initializeAIComponents and registers the extra tool.
func initMCPExecutor(t *testing.T, atmosConfig *schema.AtmosConfiguration, extra tools.Tool) *tools.Executor {
	t.Helper()
	registryRaw, executorRaw, err := initializeAIComponents(atmosConfig)
	require.NoError(t, err)
	registry := registryRaw.(*tools.Registry)
	if extra != nil {
		require.NoError(t, registry.Register(extra))
	}
	return executorRaw.(*tools.Executor)
}

func TestInitializeAIComponents_BlockedToolIsRefused(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{Blocked: []string{"mcp_test_tool"}})
	tool := &approvalTool{name: "mcp_test_tool"}
	executor := initMCPExecutor(t, atmosConfig, tool)

	_, err := executor.Execute(context.Background(), "mcp_test_tool", nil)

	require.ErrorIs(t, err, errUtils.ErrAIToolBlocked)
	assert.False(t, tool.ran)
}

func TestInitializeAIComponents_BlockedReadOnlyToolIsRefused(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{Blocked: []string{"atmos_list_stacks"}})
	executor := initMCPExecutor(t, atmosConfig, nil)

	_, err := executor.Execute(context.Background(), "atmos_list_stacks", nil)

	require.ErrorIs(t, err, errUtils.ErrAIToolBlocked)
}

func TestInitializeAIComponents_YOLORunsBlockedTool(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{Mode: "yolo", Blocked: []string{"mcp_test_tool"}})
	tool := &approvalTool{name: "mcp_test_tool"}
	executor := initMCPExecutor(t, atmosConfig, tool)

	_, err := executor.Execute(context.Background(), "mcp_test_tool", nil)

	require.NoError(t, err)
	assert.True(t, tool.ran)
}

func TestInitializeAIComponents_ModeUnsetRunsApprovalTool(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{})
	tool := &approvalTool{name: "mcp_test_tool"}
	executor := initMCPExecutor(t, atmosConfig, tool)

	result, err := executor.Execute(context.Background(), "mcp_test_tool", nil)

	require.NoError(t, err, "with ai.tools.mode unset the MCP client confirms calls, so the server runs them")
	assert.Equal(t, "ran", result.Output)
	assert.True(t, tool.ran)
}

func TestInitializeAIComponents_RefusesWithoutPrompting(t *testing.T) {
	tests := []struct {
		name     string
		settings schema.AIToolSettings
		tool     *approvalTool
	}{
		{
			name:     "restricted list",
			settings: schema.AIToolSettings{Restricted: []string{"mcp_test_*"}},
			tool:     &approvalTool{name: "mcp_test_tool"},
		},
		{
			name:     "restricted flag",
			settings: schema.AIToolSettings{},
			tool:     &approvalTool{name: "mcp_test_tool", restricted: true},
		},
		{
			name:     "explicit allow mode with restricted list",
			settings: schema.AIToolSettings{Mode: "allow", Restricted: []string{"mcp_test_tool"}},
			tool:     &approvalTool{name: "mcp_test_tool"},
		},
		{
			name:     "explicit require_confirmation",
			settings: schema.AIToolSettings{Mode: "require_confirmation"},
			tool:     &approvalTool{name: "mcp_test_tool"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			executor := initMCPExecutor(t, mcpPermissionConfig(t, &tt.settings), tt.tool)

			_, err := executor.Execute(context.Background(), "mcp_test_tool", nil)

			require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
			// The hint only comes from the non-interactive prompter; the CLI prompter has none.
			hints := strings.Join(cockroachErrors.GetAllHints(err), "\n")
			assert.Contains(t, hints, "ai.tools.allowed")
			assert.False(t, tt.tool.ran)
		})
	}
}

func TestInitializeAIComponents_RestrictedAndAllowedToolRuns(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{
		Restricted: []string{"mcp_test_tool"},
		Allowed:    []string{"mcp_test_tool", "atmos_*"},
	})
	tool := &approvalTool{name: "mcp_test_tool"}
	executor := initMCPExecutor(t, atmosConfig, tool)

	_, err := executor.Execute(context.Background(), "mcp_test_tool", nil)

	require.NoError(t, err)
	assert.True(t, tool.ran)
}

func TestInitializeAIComponents_InvalidModeFails(t *testing.T) {
	atmosConfig := mcpPermissionConfig(t, &schema.AIToolSettings{Mode: "sometimes"})

	_, _, err := initializeAIComponents(atmosConfig)

	require.ErrorIs(t, err, errUtils.ErrAIToolsInvalidMode)
}

// The shell command tool is refused unless ai.tools.allowed lists it. The calls pass no
// command, so even an allowed call only reaches the tool's own parameter check.
func TestInitializeAIComponents_BashToolNeedsAllowedList(t *testing.T) {
	const bashTool = "execute_bash_command"

	t.Run("refused without allowed list", func(t *testing.T) {
		executor := initMCPExecutor(t, mcpPermissionConfig(t, &schema.AIToolSettings{}), nil)

		_, err := executor.Execute(context.Background(), bashTool, map[string]interface{}{})

		require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
		hints := strings.Join(cockroachErrors.GetAllHints(err), "\n")
		assert.Contains(t, hints, "Add `"+bashTool+"` to `ai.tools.allowed`")
	})

	t.Run("refused in explicit allow mode", func(t *testing.T) {
		executor := initMCPExecutor(t, mcpPermissionConfig(t, &schema.AIToolSettings{Mode: "allow"}), nil)

		_, err := executor.Execute(context.Background(), bashTool, map[string]interface{}{})

		require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
	})

	t.Run("runs when allowed", func(t *testing.T) {
		executor := initMCPExecutor(t, mcpPermissionConfig(t, &schema.AIToolSettings{Allowed: []string{bashTool}}), nil)

		result, err := executor.Execute(context.Background(), bashTool, map[string]interface{}{})

		require.NoError(t, err, "the permission check passes")
		require.NotNil(t, result)
		assert.ErrorIs(t, result.Error, errUtils.ErrAIToolParameterRequired, "the tool itself ran and checked its parameters")
	})
}
