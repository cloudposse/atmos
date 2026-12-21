package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
)

// BridgedTool wraps an external MCP tool to implement the Atmos tools.Tool interface.
// It namespaces the tool name with the server name to avoid conflicts.
type BridgedTool struct {
	serverName string
	mcpTool    *mcpsdk.Tool
	session    *Session
}

// Verify BridgedTool implements tools.Tool and tools.BridgedToolInfo at compile time.
var (
	_ tools.Tool            = (*BridgedTool)(nil)
	_ tools.BridgedToolInfo = (*BridgedTool)(nil)
)

// NewBridgedTool creates a new BridgedTool from an MCP tool definition.
func NewBridgedTool(serverName string, tool *mcpsdk.Tool, session *Session) *BridgedTool {
	return &BridgedTool{
		serverName: serverName,
		mcpTool:    tool,
		session:    session,
	}
}

// Name returns the namespaced tool name (e.g., "aws-eks__list_clusters").
// Uses double underscore as separator and sanitizes to match AI provider requirements
// (Anthropic requires tool names to match ^[a-zA-Z0-9_-]{1,128}$).
func (t *BridgedTool) Name() string {
	return sanitizeToolName(t.serverName + "__" + t.mcpTool.Name)
}

// maxToolNameLen is the maximum length for AI provider tool names.
const maxToolNameLen = 128

// sanitizeToolName replaces any character not in [a-zA-Z0-9_-] with underscore,
// and truncates to maxToolNameLen characters to satisfy AI provider constraints.
func sanitizeToolName(name string) string {
	result := strings.Map(func(r rune) rune {
		if isToolNameChar(r) {
			return r
		}
		return '_'
	}, name)
	if len(result) > maxToolNameLen {
		result = result[:maxToolNameLen]
	}
	return result
}

// isToolNameChar returns true if the rune is allowed in AI provider tool names.
func isToolNameChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

// Description returns the tool's description from the MCP server.
func (t *BridgedTool) Description() string {
	return t.mcpTool.Description
}

// Parameters extracts parameter definitions from the MCP tool's InputSchema.
func (t *BridgedTool) Parameters() []tools.Parameter {
	schema, ok := t.mcpTool.InputSchema.(map[string]any)
	if !ok {
		return nil
	}

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return nil
	}

	// Extract required fields.
	requiredSet := make(map[string]bool)
	if reqList, ok := schema["required"].([]any); ok {
		for _, r := range reqList {
			if s, ok := r.(string); ok {
				requiredSet[s] = true
			}
		}
	}

	params := make([]tools.Parameter, 0, len(props))
	for name, propRaw := range props {
		prop, ok := propRaw.(map[string]any)
		if !ok {
			continue
		}

		p := tools.Parameter{
			Name:     name,
			Required: requiredSet[name],
		}

		if desc, ok := prop["description"].(string); ok {
			p.Description = desc
		}

		if typeName, ok := prop["type"].(string); ok {
			p.Type = mapJSONSchemaType(typeName)
		} else {
			p.Type = tools.ParamTypeString
		}

		if p.Type == tools.ParamTypeArray {
			p.Items = arrayItemSchema(prop)
		}

		params = append(params, p)
	}

	return params
}

// arrayItemSchema returns the element schema declared by an external array
// property, unchanged. It is empty (unconstrained) when none can be forwarded:
// no object schema, or one with a $ref, whose definitions are not carried over.
func arrayItemSchema(prop map[string]any) map[string]any {
	items, ok := prop["items"].(map[string]any)
	if !ok || hasSchemaRef(items) {
		return map[string]any{}
	}
	return items
}

var (
	// Keywords that hold a single nested JSON Schema.
	subschemaKeywords = []string{
		"items", "additionalItems", "additionalProperties", "contains",
		"not", "if", "then", "else", "propertyNames",
		"unevaluatedItems", "unevaluatedProperties", "contentSchema",
	}
	// Keywords that map arbitrary names (such as property names) to nested JSON Schemas.
	subschemaMapKeywords = []string{
		"properties", "patternProperties", "dependentSchemas", "dependencies", "$defs", "definitions",
	}
	// Keywords that hold a list of nested JSON Schemas.
	subschemaListKeywords = []string{
		"allOf", "anyOf", "oneOf", "prefixItems", "items",
	}
)

// hasSchemaRef reports whether schema or any nested subschema contains a $ref keyword.
func hasSchemaRef(schema map[string]any) bool {
	if _, ok := schema["$ref"]; ok {
		return true
	}
	return hasSubschemaRef(schema) || hasSubschemaMapRef(schema) || hasSubschemaListRef(schema)
}

func hasSubschemaRef(schema map[string]any) bool {
	for _, key := range subschemaKeywords {
		if sub, ok := schema[key].(map[string]any); ok && hasSchemaRef(sub) {
			return true
		}
	}
	return false
}

func hasSubschemaMapRef(schema map[string]any) bool {
	for _, key := range subschemaMapKeywords {
		if entries, ok := schema[key].(map[string]any); ok && mapHasSchemaRef(entries) {
			return true
		}
	}
	return false
}

func hasSubschemaListRef(schema map[string]any) bool {
	for _, key := range subschemaListKeywords {
		if list, ok := schema[key].([]any); ok && listHasSchemaRef(list) {
			return true
		}
	}
	return false
}

// mapHasSchemaRef reports whether any schema value in entries contains a $ref keyword.
func mapHasSchemaRef(entries map[string]any) bool {
	for _, entry := range entries {
		if sub, ok := entry.(map[string]any); ok && hasSchemaRef(sub) {
			return true
		}
	}
	return false
}

// listHasSchemaRef reports whether any schema element in list contains a $ref keyword.
func listHasSchemaRef(list []any) bool {
	for _, entry := range list {
		if sub, ok := entry.(map[string]any); ok && hasSchemaRef(sub) {
			return true
		}
	}
	return false
}

// Execute calls the tool on the external MCP server and returns a tools.Result.
func (t *BridgedTool) Execute(ctx context.Context, params map[string]interface{}) (*tools.Result, error) {
	result, err := t.session.CallTool(ctx, t.mcpTool.Name, params)
	if err != nil {
		// An unknown result is not reported as a failure, so the model does not just repeat a call
		// that may have changed something.
		outcome := "execution failed"
		if errors.Is(err, errUtils.ErrMCPToolResultUnknown) {
			outcome = "outcome is unknown"
		}
		return &tools.Result{
			Success: false,
			Output:  fmt.Sprintf("MCP tool %q %s: %v", t.Name(), outcome, err),
			Error:   err,
		}, nil
	}

	output := ExtractTextContent(result)

	if result.IsError {
		return &tools.Result{
			Success: false,
			Output:  output,
			Error:   fmt.Errorf("%w: server %q, tool %q: %s", errUtils.ErrMCPServerToolError, t.serverName, t.mcpTool.Name, output),
		}, nil
	}

	return &tools.Result{
		Success: true,
		Output:  output,
		Data:    map[string]interface{}{"result": output},
	}, nil
}

// RequiresPermission returns true — external tools require permission by default.
func (t *BridgedTool) RequiresPermission() bool {
	return true
}

// IsRestricted returns false.
func (t *BridgedTool) IsRestricted() bool {
	return false
}

// ServerName returns the server name.
func (t *BridgedTool) ServerName() string {
	return t.serverName
}

// Timeout returns the server's configured request timeout, so the AI tool executor allows a
// tool call as long as the server's own `timeout` setting does.
func (t *BridgedTool) Timeout() time.Duration {
	if t.session == nil {
		return 0
	}
	return t.session.requestTimeout()
}

// OriginalName returns the tool name without the server prefix.
func (t *BridgedTool) OriginalName() string {
	return t.mcpTool.Name
}

// ExtractTextContent extracts text from an MCP CallToolResult.
func ExtractTextContent(result *mcpsdk.CallToolResult) string {
	if result == nil {
		return ""
	}
	var parts []string
	for _, content := range result.Content {
		if tc, ok := content.(*mcpsdk.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// BridgeTools creates BridgedTools for all tools from a session.
func BridgeTools(session *Session) []*BridgedTool {
	mcpTools := session.Tools()
	bridged := make([]*BridgedTool, len(mcpTools))
	for i, tool := range mcpTools {
		bridged[i] = NewBridgedTool(session.Name(), tool, session)
	}
	return bridged
}

// mapJSONSchemaType converts a JSON Schema type to an Atmos ParamType.
func mapJSONSchemaType(jsonType string) tools.ParamType {
	switch jsonType {
	case "string":
		return tools.ParamTypeString
	case "integer", "number":
		return tools.ParamTypeInt
	case "boolean":
		return tools.ParamTypeBool
	case "array":
		return tools.ParamTypeArray
	case "object":
		return tools.ParamTypeObject
	default:
		return tools.ParamTypeString
	}
}
