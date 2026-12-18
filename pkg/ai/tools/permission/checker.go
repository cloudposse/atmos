package permission

import (
	"context"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
)

// Tool interface (minimal interface needed for permission checking).
type Tool interface {
	Name() string
	Description() string
	// IsRestricted reports whether the tool always needs confirmation, like an entry in ai.tools.restricted.
	IsRestricted() bool
	// RequiresPermission reports whether the tool needs approval before it runs (it writes or executes).
	// Read-only tools return false and run without a prompt unless they are listed in ai.tools.restricted.
	RequiresPermission() bool
}

// Checker handles permission checking for tool execution.
type Checker struct {
	config   *Config
	prompter Prompter
}

// Prompter defines the interface for user prompting.
type Prompter interface {
	// Prompt asks the user for permission to execute a tool.
	Prompt(ctx context.Context, tool Tool, params map[string]interface{}) (bool, error)
}

// NewChecker creates a new permission checker.
func NewChecker(config *Config, prompter Prompter) *Checker {
	if config == nil {
		config = &Config{
			Mode: ModePrompt,
		}
	}

	return &Checker{
		config:   config,
		prompter: prompter,
	}
}

// CheckPermission checks if a tool can be executed. Every tool is checked, read-only
// tools included, in this order:
//
//  1. YOLO mode allows everything (including blocked tools).
//  2. A tool in the blocked list is refused.
//  3. Mode deny refuses every tool; mode allow allows every tool (except restricted
//     tools when ConfirmRestricted is set).
//  4. A tool in the allowed list is allowed.
//  5. A tool in the restricted list, or one that flags itself restricted, prompts.
//  6. A tool that requires permission prompts.
//  7. Anything else (an unlisted read-only tool) is allowed without a prompt.
//
// A nil checker allows only tools that need no approval.
func (c *Checker) CheckPermission(ctx context.Context, tool Tool, params map[string]interface{}) (bool, error) {
	if c == nil {
		return checkWithoutChecker(tool)
	}

	toolName := tool.Name()

	// YOLO mode - allow everything (dangerous!).
	if c.config.YOLOMode {
		return true, nil
	}

	// Check if tool is blocked.
	if c.isBlocked(toolName) {
		return false, fmt.Errorf("%w: %s", errUtils.ErrAIToolBlocked, toolName)
	}

	restricted := c.isRestricted(toolName) || tool.IsRestricted()

	// Check global mode.
	if decided, allowed, err := c.checkMode(restricted); decided {
		return allowed, err
	}

	// Check if tool is in allowed list (auto-allow).
	if c.isAllowed(toolName) {
		return true, nil
	}

	// Always prompt for restricted tools, then for tools that write or execute.
	if restricted || tool.RequiresPermission() {
		return c.promptUser(ctx, tool, params)
	}

	// Default: read-only tools that are not listed run without a prompt.
	return true, nil
}

// checkWithoutChecker decides for a nil checker: only tools that need no approval run.
func checkWithoutChecker(tool Tool) (bool, error) {
	if tool.RequiresPermission() || tool.IsRestricted() {
		return false, fmt.Errorf("%w: %s", errUtils.ErrAINoPrompter, tool.Name())
	}
	return true, nil
}

// checkMode applies the global mode. It reports whether the mode decided the request.
func (c *Checker) checkMode(restricted bool) (decided bool, allowed bool, err error) {
	switch c.config.Mode {
	case ModeAllow:
		if restricted && c.config.ConfirmRestricted {
			return false, false, nil
		}
		return true, true, nil

	case ModeDeny:
		return true, false, errUtils.ErrAIToolsDisabled

	case ModeYOLO:
		return true, true, nil

	case ModePrompt:
		// Continue to specific checks.
	}
	return false, false, nil
}

// isAllowed checks if a tool is in the allowed list.
func (c *Checker) isAllowed(toolName string) bool {
	for _, pattern := range c.config.Allowed {
		if MatchesPattern(toolName, pattern) {
			return true
		}
	}
	return false
}

// isRestricted checks if a tool is in the restricted list.
func (c *Checker) isRestricted(toolName string) bool {
	for _, pattern := range c.config.Restricted {
		if MatchesPattern(toolName, pattern) {
			return true
		}
	}
	return false
}

// isBlocked checks if a tool is in the blocked list.
func (c *Checker) isBlocked(toolName string) bool {
	for _, pattern := range c.config.Blocked {
		if MatchesPattern(toolName, pattern) {
			return true
		}
	}
	return false
}

// promptUser prompts the user for permission.
func (c *Checker) promptUser(ctx context.Context, tool Tool, params map[string]interface{}) (bool, error) {
	if c.prompter == nil {
		// No prompter available - default to deny for safety.
		return false, fmt.Errorf("%w: %s", errUtils.ErrAINoPrompter, tool.Name())
	}

	allowed, err := c.prompter.Prompt(ctx, tool, params)
	if err != nil {
		return false, fmt.Errorf("prompt failed: %w", err)
	}

	return allowed, nil
}

// MatchesPattern checks if a tool name matches a pattern (supports wildcards).
func MatchesPattern(toolName, pattern string) bool {
	// Simple wildcard matching: "atmos_*" matches "atmos_describe_component".
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(toolName, prefix)
	}

	// Exact match.
	return toolName == pattern
}
