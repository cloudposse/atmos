package tools

import (
	"context"
	"time"
)

// Tool represents an executable operation that AI can perform.
type Tool interface {
	// Name returns the unique tool name.
	Name() string

	// Description returns a description of what the tool does.
	Description() string

	// Parameters returns the list of parameters this tool accepts.
	Parameters() []Parameter

	// Execute runs the tool with the given parameters.
	Execute(ctx context.Context, params map[string]interface{}) (*Result, error)

	// RequiresPermission returns true if this tool needs user permission.
	RequiresPermission() bool

	// IsRestricted returns true if this tool is always restricted (requires confirmation).
	IsRestricted() bool
}

// Parameter defines a tool parameter.
type Parameter struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Type        ParamType   `json:"type"`
	Required    bool        `json:"required"`
	Default     interface{} `json:"default,omitempty"`
	// Items is the JSON Schema of the elements of an array parameter. Nil means
	// string elements; an empty schema leaves the elements unconstrained.
	Items map[string]interface{} `json:"items,omitempty"`
}

// ItemSchema returns the element schema of an array parameter.
// LLM providers such as Gemini and OpenAI reject array schemas without one.
func (p *Parameter) ItemSchema() map[string]interface{} {
	if p.Items == nil {
		return map[string]interface{}{"type": string(ParamTypeString)}
	}
	return p.Items
}

// ParamType represents the type of a parameter.
type ParamType string

const (
	// ParamTypeString is a string parameter.
	ParamTypeString ParamType = "string"
	// ParamTypeInt is an integer parameter.
	// Note: JSON Schema uses "integer", not "int".
	ParamTypeInt ParamType = "integer"
	// ParamTypeNumber is a floating point parameter.
	ParamTypeNumber ParamType = "number"
	// ParamTypeBool is a boolean parameter.
	// Note: JSON Schema uses "boolean", not "bool".
	ParamTypeBool ParamType = "boolean"
	// ParamTypeArray is an array parameter.
	ParamTypeArray ParamType = "array"
	// ParamTypeObject is an object parameter.
	ParamTypeObject ParamType = "object"
)

// Result contains the result of tool execution.
type Result struct {
	Success bool                   `json:"success"`
	Output  string                 `json:"output"`
	Error   error                  `json:"error,omitempty"`
	Data    map[string]interface{} `json:"data,omitempty"`
}

// BridgedToolInfo is an optional interface for tools that originate from external servers (e.g., MCP).
// Tools implementing this interface provide human-readable names for display.
type BridgedToolInfo interface {
	// ServerName returns the server that provides this tool.
	ServerName() string
	// OriginalName returns the tool's original name (before sanitization).
	OriginalName() string
}

// TimeoutProvider is an optional interface for tools that set their own execution time limit,
// for example an external MCP server with a configured `timeout`. A positive Timeout replaces
// the executor's default limit for that tool.
type TimeoutProvider interface {
	Timeout() time.Duration
}

// Category represents a tool category.
type Category string

const (
	// CategoryAtmos represents Atmos-specific tools.
	CategoryAtmos Category = "atmos"
	// CategoryFile represents file operation tools.
	CategoryFile Category = "file"
	// CategorySystem represents system operation tools.
	CategorySystem Category = "system"
	// CategoryMCP represents MCP-provided tools.
	CategoryMCP Category = "mcp"
)
