package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
)

const (
	// DefaultTimeout is the default timeout for tool execution.
	DefaultTimeout = 30 * time.Second
)

// Executor executes tools with permission checking.
type Executor struct {
	registry    *Registry
	permChecker *permission.Checker
	timeout     time.Duration
}

// NewExecutor creates a new tool executor.
func NewExecutor(registry *Registry, permChecker *permission.Checker, timeout time.Duration) *Executor {
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	return &Executor{
		registry:    registry,
		permChecker: permChecker,
		timeout:     timeout,
	}
}

// Execute runs a tool with the given parameters. Every call goes through the permission
// checker, read-only tools included, so ai.tools.blocked and ai.tools.restricted apply to
// all tools. The tool output, error text and structured data are masked before they are
// returned, so registered secrets and known secret patterns never reach the model or an MCP client.
func (e *Executor) Execute(ctx context.Context, toolName string, params map[string]interface{}, opts ...ExecuteOption) (*Result, error) {
	// Get tool from registry.
	tool, err := e.registry.Get(toolName)
	if err != nil {
		return nil, err
	}

	options := newExecuteOptions(opts)

	// An active scope (for example a skill's allowed tools) can rule the tool out entirely.
	if !options.permits(toolName) {
		notInScope := fmt.Errorf("%w: %s", errUtils.ErrAIToolNotInSkill, toolName)
		return &Result{Success: false, Error: notInScope}, notInScope
	}

	// Check permissions.
	allowed, err := e.permChecker.CheckPermission(ctx, options.permissionView(tool), params)
	if err != nil {
		return nil, fmt.Errorf("permission check failed: %w", err)
	}

	if !allowed {
		return &Result{
			Success: false,
			Error:   errUtils.ErrAIToolExecutionDenied,
		}, errUtils.ErrAIToolExecutionDenied
	}

	// Create timeout context.
	execCtx, cancel := context.WithTimeout(ctx, e.timeoutFor(tool))
	defer cancel()

	// Execute tool.
	result, err := tool.Execute(execCtx, params)
	if err != nil {
		maskedErr := maskError(err)
		return &Result{
			Success: false,
			Error:   fmt.Errorf("%w: %w", errUtils.ErrAIToolExecutionFailed, maskedErr),
		}, maskedErr
	}

	maskResult(result)

	return result, nil
}

// timeoutFor returns the execution time limit for a tool: its own limit when it provides a
// positive one (see TimeoutProvider), otherwise the executor's.
func (e *Executor) timeoutFor(tool Tool) time.Duration {
	if provider, ok := tool.(TimeoutProvider); ok && provider.Timeout() > 0 {
		return provider.Timeout()
	}
	return e.timeout
}

// DisplayName returns a human-readable name for a tool.
// For bridged tools (e.g., MCP), returns "server → clean_tool_name".
// For other tools, returns the tool name as-is.
func (e *Executor) DisplayName(toolName string) string {
	tool, err := e.registry.Get(toolName)
	if err != nil {
		return toolName
	}
	if bridged, ok := tool.(BridgedToolInfo); ok {
		return bridged.ServerName() + " → " + cleanToolName(bridged.OriginalName())
	}
	return toolName
}

// cleanToolName converts a raw MCP tool name to a human-readable format.
// Many MCP servers use namespace prefixes like "aws___search_documentation"
// where "___" represents a namespace separator. This function replaces
// multiple consecutive underscores with a single dot for readability.
func cleanToolName(name string) string {
	// Replace runs of 2+ underscores with a dot (namespace separator).
	var b strings.Builder
	underscoreCount := 0
	for _, r := range name {
		if r == '_' {
			underscoreCount++
			continue
		}
		if underscoreCount > 0 {
			if underscoreCount >= 2 {
				b.WriteRune('.')
			} else {
				b.WriteRune('_')
			}
			underscoreCount = 0
		}
		b.WriteRune(r)
	}
	// Handle trailing underscores.
	if underscoreCount > 0 {
		if underscoreCount >= 2 {
			b.WriteRune('.')
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

// ExecuteBatch runs multiple tools in sequence.
func (e *Executor) ExecuteBatch(ctx context.Context, calls []ToolCall, opts ...ExecuteOption) ([]*Result, error) {
	results := make([]*Result, len(calls))

	for i, call := range calls {
		result, err := e.Execute(ctx, call.Tool, call.Params, opts...)
		if err != nil {
			// Continue with other tools even if one fails.
			results[i] = &Result{
				Success: false,
				Error:   err,
			}
			continue
		}

		results[i] = result
	}

	return results, nil
}

// ToolCall represents a tool execution request.
type ToolCall struct {
	Tool   string                 `json:"tool"`
	Params map[string]interface{} `json:"params"`
}

// ListTools returns all available tools from the registry.
func (e *Executor) ListTools() []Tool {
	if e.registry == nil {
		return nil
	}
	return e.registry.List()
}
