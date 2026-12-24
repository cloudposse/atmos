package tools

import (
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
)

// Scope narrows which tools a caller may use, for example to the tool lists of an
// active AI skill. Tools the scope does not allow are neither offered to the model
// nor run, and tools the scope restricts always need confirmation.
type Scope interface {
	// IsToolAllowed reports whether the tool may be offered and run.
	IsToolAllowed(toolName string) bool
	// IsToolRestricted reports whether the tool needs confirmation before it runs.
	IsToolRestricted(toolName string) bool
}

// ExecuteOption adjusts a single Execute call.
type ExecuteOption func(*executeOptions)

type executeOptions struct {
	scope Scope
}

// WithScope limits the call to the tools the scope allows and treats the tools it
// restricts as restricted. A nil scope changes nothing.
func WithScope(scope Scope) ExecuteOption {
	return func(o *executeOptions) {
		o.scope = scope
	}
}

// newExecuteOptions applies the options to a zero value.
func newExecuteOptions(opts []ExecuteOption) executeOptions {
	var o executeOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// permits reports whether the scope (if any) allows the tool.
func (o executeOptions) permits(toolName string) bool {
	return o.scope == nil || o.scope.IsToolAllowed(toolName)
}

// permissionView returns the tool as the permission checker should see it: a tool the
// scope restricts reports itself restricted, so the checker asks for confirmation.
func (o executeOptions) permissionView(tool Tool) permission.Tool {
	if o.scope != nil && !tool.IsRestricted() && o.scope.IsToolRestricted(tool.Name()) {
		return restrictedTool{Tool: tool}
	}
	return tool
}

// restrictedTool marks a tool restricted for one permission check.
type restrictedTool struct {
	Tool
}

// IsRestricted is always true.
func (restrictedTool) IsRestricted() bool { return true }

// FilterTools returns the tools the scope allows, in their original order. A nil
// scope returns the list unchanged.
func FilterTools(list []Tool, scope Scope) []Tool {
	if scope == nil {
		return list
	}
	filtered := make([]Tool, 0, len(list))
	for _, tool := range list {
		if scope.IsToolAllowed(tool.Name()) {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}
