package gemini

import (
	"context"
	"math"
	"time"

	"google.golang.org/genai"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/agent/base"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// ProviderName is the name of this provider for configuration lookup.
	ProviderName = "gemini"
	// DefaultMaxTokens is the default maximum number of tokens in AI responses.
	DefaultMaxTokens = 8192
	// DefaultModel is the default Gemini model.
	DefaultModel = "gemini-3.8-flash"
	// DefaultAPIKeyEnvVar is the default environment variable name for the API key (used in error hints).
	DefaultAPIKeyEnvVar = "GEMINI_API_KEY"
)

// Client provides a simplified interface to the Gemini API for Atmos.
type Client struct {
	client *genai.Client
	config *base.Config
}

// NewClient creates a new Gemini client from Atmos configuration.
func NewClient(ctx context.Context, atmosConfig *schema.AtmosConfiguration) (*Client, error) {
	defer perf.Track(atmosConfig, "gemini.NewClient")()

	// Extract AI configuration using shared utility.
	config := base.ExtractConfig(atmosConfig, ProviderName, base.ProviderDefaults{
		Model:         DefaultModel,
		DefaultAPIKey: "",
		MaxTokens:     DefaultMaxTokens,
	})

	if !config.Enabled {
		return nil, errUtils.ErrAIDisabledInConfiguration
	}

	// API key is resolved by !env YAML function during config loading.
	apiKey := config.APIKey
	if apiKey == "" {
		return nil, errUtils.Build(errUtils.ErrAIAPIKeyNotFound).
			WithContext("provider", ProviderName).
			WithHint("Set api_key with !env in atmos.yaml providers config, e.g. api_key: !env " + DefaultAPIKeyEnvVar).
			Err()
	}

	// Never send the API key in cleartext over http (except to a local loopback endpoint).
	if err := base.ValidateProviderBaseURL(config.BaseURL, true); err != nil {
		return nil, err
	}

	// Create Gemini client, honoring a custom base_url when configured.
	timeout := requestTimeout(atmosConfig)
	client, err := newGenaiClient(ctx, &genai.ClientConfig{
		APIKey:      apiKey,
		HTTPClient:  base.NewProviderHTTPClient(timeout),
		HTTPOptions: genai.HTTPOptions{Timeout: &timeout, BaseURL: config.BaseURL},
	})
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrAIClientCreation).
			WithCause(err).
			WithContext("provider", ProviderName).
			Err()
	}

	return &Client{
		client: client,
		config: config,
	}, nil
}

// newGenaiClient creates the SDK client. It is a variable so tests can capture the config passed to it.
var newGenaiClient = genai.NewClient

// requestTimeout returns the HTTP request timeout, honoring ai.timeout_seconds.
func requestTimeout(atmosConfig *schema.AtmosConfiguration) time.Duration {
	if atmosConfig != nil && atmosConfig.AI.TimeoutSeconds > 0 {
		return time.Duration(atmosConfig.AI.TimeoutSeconds) * time.Second
	}
	return base.DefaultRequestTimeout
}

// generateContentConfig builds the request config shared by every send method.
// It applies the configured max_tokens as the response limit; zero leaves the model default.
func (c *Client) generateContentConfig(geminiTools []*genai.Tool) *genai.GenerateContentConfig {
	config := &genai.GenerateContentConfig{
		Tools: geminiTools,
	}
	if c.config.MaxTokens > 0 {
		// MaxOutputTokens is an int32; clamp so a very large configured value cannot wrap on 64-bit systems.
		config.MaxOutputTokens = int32(min(c.config.MaxTokens, math.MaxInt32))
	}
	return config
}

// SendMessage sends a message to the AI and returns the response.
func (c *Client) SendMessage(ctx context.Context, message string) (string, error) {
	defer perf.Track(nil, "gemini.Client.SendMessage")()

	// Use the convenience function to create content from text.
	content := genai.NewContentFromText(message, genai.RoleUser)

	response, err := c.client.Models.GenerateContent(ctx, c.config.Model, []*genai.Content{content}, c.generateContentConfig(nil))
	if err != nil {
		return "", errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			Err()
	}

	// Extract text from response.
	if len(response.Candidates) == 0 {
		return "", errUtils.ErrAINoResponseCandidates
	}

	if response.Candidates[0].Content == nil || len(response.Candidates[0].Content.Parts) == 0 {
		return "", errUtils.ErrAINoResponseContent
	}

	// Get the first text part.
	part := response.Candidates[0].Content.Parts[0]
	if part.Text == "" {
		return "", errUtils.ErrAIResponseNotText
	}

	return part.Text, nil
}

// SendMessageWithTools sends a message with available tools.
func (c *Client) SendMessageWithTools(ctx context.Context, message string, availableTools []tools.Tool) (*types.Response, error) {
	defer perf.Track(nil, "gemini.Client.SendMessageWithTools")()

	// Convert our tools to Gemini's format.
	geminiTools := convertToolsToGeminiFormat(availableTools)

	// Create content from user message.
	content := genai.NewContentFromText(message, genai.RoleUser)

	// Create GenerateContentConfig with tools.
	config := c.generateContentConfig(geminiTools)

	// Send message with tools.
	response, err := c.client.Models.GenerateContent(ctx, c.config.Model, []*genai.Content{content}, config)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("tools_count", len(availableTools)).
			Err()
	}

	// Parse response.
	return parseGeminiResponse(response)
}

// SendMessageWithHistory sends messages with full conversation history.
func (c *Client) SendMessageWithHistory(ctx context.Context, messages []types.Message) (string, error) {
	defer perf.Track(nil, "gemini.Client.SendMessageWithHistory")()

	// Convert messages to Gemini format.
	geminiContents := convertMessagesToGeminiFormat(messages)

	// Send messages.
	response, err := c.client.Models.GenerateContent(ctx, c.config.Model, geminiContents, c.generateContentConfig(nil))
	if err != nil {
		return "", errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("messages_count", len(messages)).
			Err()
	}

	// Extract text from response.
	if len(response.Candidates) == 0 {
		return "", errUtils.ErrAINoResponseCandidates
	}

	if response.Candidates[0].Content == nil || len(response.Candidates[0].Content.Parts) == 0 {
		return "", errUtils.ErrAINoResponseContent
	}

	// Get the first text part.
	part := response.Candidates[0].Content.Parts[0]
	if part.Text == "" {
		return "", errUtils.ErrAIResponseNotText
	}

	return part.Text, nil
}

// SendMessageWithToolsAndHistory sends messages with full conversation history and available tools.
func (c *Client) SendMessageWithToolsAndHistory(ctx context.Context, messages []types.Message, availableTools []tools.Tool) (*types.Response, error) {
	defer perf.Track(nil, "gemini.Client.SendMessageWithToolsAndHistory")()

	// Convert messages to Gemini format.
	geminiContents := convertMessagesToGeminiFormat(messages)

	// Convert tools to Gemini format.
	geminiTools := convertToolsToGeminiFormat(availableTools)

	// Create GenerateContentConfig with tools.
	config := c.generateContentConfig(geminiTools)

	// Send messages with tools.
	response, err := c.client.Models.GenerateContent(ctx, c.config.Model, geminiContents, config)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("messages_count", len(messages)).
			WithContext("tools_count", len(availableTools)).
			Err()
	}

	// Parse response.
	return parseGeminiResponse(response)
}

// SendMessageWithSystemPromptAndTools sends messages with system prompt, conversation history, and available tools.
// For Gemini, caching happens automatically and is free.
// The system prompt and atmosMemory are prepended as system messages (converted to user role).
func (c *Client) SendMessageWithSystemPromptAndTools(
	ctx context.Context,
	systemPrompt string,
	atmosMemory string,
	messages []types.Message,
	availableTools []tools.Tool,
) (*types.Response, error) {
	defer perf.Track(nil, "gemini.Client.SendMessageWithSystemPromptAndTools")()

	// Build messages with system prompts prepended using shared utility.
	systemMessages := base.PrependSystemMessages(systemPrompt, atmosMemory, messages)

	// Call existing method with system messages prepended.
	// Gemini automatically caches content (free, any length).
	return c.SendMessageWithToolsAndHistory(ctx, systemMessages, availableTools)
}

// convertMessagesToGeminiFormat converts our Message slice to Gemini's Content format.
func convertMessagesToGeminiFormat(messages []types.Message) []*genai.Content {
	geminiContents := make([]*genai.Content, 0, len(messages))

	for _, msg := range messages {
		// Map role to Gemini role.
		var role string
		switch msg.Role {
		case types.RoleUser:
			role = genai.RoleUser
		case types.RoleAssistant:
			role = genai.RoleModel
		case types.RoleSystem:
			// Gemini doesn't support system messages in the same way.
			// We can prepend system messages as user messages or skip them.
			// For now, treat system messages as user messages.
			role = genai.RoleUser
		default:
			role = genai.RoleUser
		}

		// Create content with text part.
		content := &genai.Content{
			Role: role,
			Parts: []*genai.Part{
				{
					Text: msg.Content,
				},
			},
		}

		geminiContents = append(geminiContents, content)
	}

	return geminiContents
}

// convertToolsToGeminiFormat converts our Tool interface to Gemini's function format.
func convertToolsToGeminiFormat(availableTools []tools.Tool) []*genai.Tool {
	if len(availableTools) == 0 {
		return nil
	}

	// Create function declarations.
	functionDeclarations := make([]*genai.FunctionDeclaration, 0, len(availableTools))

	for _, tool := range availableTools {
		functionDecl := &genai.FunctionDeclaration{
			Name:        tool.Name(),
			Description: tool.Description(),
		}
		setGeminiParameters(functionDecl, tool.Parameters())

		functionDeclarations = append(functionDeclarations, functionDecl)
	}

	// Gemini expects tools as an array with a single Tool containing all function declarations.
	return []*genai.Tool{
		{
			FunctionDeclarations: functionDeclarations,
		},
	}
}

// setGeminiParameters sets the parameters schema of a function declaration.
// The genai.Schema conversion needs a type for every array element and keeps only
// some keywords, so tools with untyped elements or other constraints (numeric
// enums, minimum, pattern and so on) are declared with plain JSON Schema instead.
func setGeminiParameters(decl *genai.FunctionDeclaration, params []tools.Parameter) {
	for _, param := range params {
		if param.Type == tools.ParamTypeArray && !isTypedSchema(param.ItemSchema()) {
			properties, required := base.BuildToolParameterSchema(params)
			decl.ParametersJsonSchema = map[string]interface{}{
				"type":       string(tools.ParamTypeObject),
				"properties": properties,
				"required":   required,
			}
			return
		}
	}

	properties, required := convertToolParametersToGeminiSchema(params)
	decl.Parameters = &genai.Schema{
		Type:       genai.TypeObject,
		Properties: properties,
		Required:   required,
	}
}

// geminiSchemaKeywords are the JSON Schema keywords that convertGeminiItemSchema keeps.
var geminiSchemaKeywords = map[string]bool{
	"type": true, "description": true, "items": true, "properties": true, "required": true, "enum": true,
}

// isTypedSchema reports whether a JSON Schema and everything nested in it
// declare a type and only constraints that convertGeminiItemSchema preserves.
func isTypedSchema(schema map[string]interface{}) bool {
	for keyword := range schema {
		if !geminiSchemaKeywords[keyword] {
			return false
		}
	}
	typeName, _ := schema["type"].(string)
	if enum, ok := schema["enum"]; ok && (tools.ParamType(typeName) != tools.ParamTypeString || !allStrings(enum)) {
		return false
	}
	switch tools.ParamType(typeName) {
	case tools.ParamTypeString, tools.ParamTypeInt, tools.ParamTypeNumber, tools.ParamTypeBool:
		return true
	case tools.ParamTypeArray:
		items, _ := schema["items"].(map[string]interface{})
		return isTypedSchema(items)
	case tools.ParamTypeObject:
		return hasTypedProperties(schema)
	default:
		return false
	}
}

// hasTypedProperties reports whether an object schema declares at least one
// property and all of them are typed. Gemini rejects an OBJECT with empty properties.
func hasTypedProperties(schema map[string]interface{}) bool {
	properties, _ := schema["properties"].(map[string]interface{})
	for _, property := range properties {
		nested, _ := property.(map[string]interface{})
		if !isTypedSchema(nested) {
			return false
		}
	}
	return len(properties) > 0
}

// mapGeminiType maps a parameter type to a Gemini Type.
func mapGeminiType(paramType tools.ParamType) genai.Type {
	switch paramType {
	case "string":
		return genai.TypeString
	case "number":
		return genai.TypeNumber
	case "integer":
		return genai.TypeInteger
	case "boolean":
		return genai.TypeBoolean
	case "array":
		return genai.TypeArray
	case "object":
		return genai.TypeObject
	default:
		return genai.TypeString // Default to string.
	}
}

// convertToolParametersToGeminiSchema converts tool parameters to Gemini schema properties and required fields.
func convertToolParametersToGeminiSchema(params []tools.Parameter) (map[string]*genai.Schema, []string) {
	properties := make(map[string]*genai.Schema)
	required := make([]string, 0)

	for _, param := range params {
		property := &genai.Schema{
			Type:        mapGeminiType(param.Type),
			Description: param.Description,
		}
		if param.Type == tools.ParamTypeArray {
			property.Items = convertGeminiItemSchema(param.ItemSchema())
		}
		properties[param.Name] = property

		if param.Required {
			required = append(required, param.Name)
		}
	}

	return properties, required
}

// convertGeminiItemSchema converts the JSON Schema of array elements, keeping
// nested arrays and objects. Untyped schemas are handled by setGeminiParameters.
func convertGeminiItemSchema(schema map[string]interface{}) *genai.Schema {
	typeName, _ := schema["type"].(string)
	description, _ := schema["description"].(string)
	result := &genai.Schema{Type: mapGeminiType(tools.ParamType(typeName)), Description: description}

	if items, ok := schema["items"].(map[string]interface{}); ok || result.Type == genai.TypeArray {
		result.Items = convertGeminiItemSchema(items)
	}
	if properties, ok := schema["properties"].(map[string]interface{}); ok {
		result.Properties = make(map[string]*genai.Schema, len(properties))
		for name, property := range properties {
			nested, _ := property.(map[string]interface{})
			result.Properties[name] = convertGeminiItemSchema(nested)
		}
	}
	result.Required = filterRequired(stringValues(schema["required"]), result.Properties)
	result.Enum = stringValues(schema["enum"])

	return result
}

// filterRequired keeps only required names that exist in properties.
func filterRequired(required []string, properties map[string]*genai.Schema) []string {
	if len(required) == 0 || len(properties) == 0 {
		return nil
	}
	var filtered []string
	for _, name := range required {
		if _, ok := properties[name]; ok {
			filtered = append(filtered, name)
		}
	}
	return filtered
}

// allStrings reports whether value is a decoded JSON array of strings.
func allStrings(value interface{}) bool {
	values, ok := value.([]interface{})
	if !ok {
		return false
	}
	for _, v := range values {
		if _, ok := v.(string); !ok {
			return false
		}
	}
	return true
}

// stringValues returns the strings in a decoded JSON array.
func stringValues(value interface{}) []string {
	values, _ := value.([]interface{})
	var result []string
	for _, v := range values {
		if s, ok := v.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// parseGeminiResponse parses a Gemini response into our Response format.
func parseGeminiResponse(response *genai.GenerateContentResponse) (*types.Response, error) {
	result := &types.Response{
		Content:   "",
		ToolCalls: make([]types.ToolCall, 0),
	}

	// Check if we have candidates.
	if len(response.Candidates) == 0 {
		return nil, errUtils.ErrAINoResponseCandidates
	}

	candidate := response.Candidates[0]

	// Map finish reason to stop reason.
	result.StopReason = mapGeminiFinishReason(candidate.FinishReason)

	// Extract text content from candidate parts.
	extractGeminiTextContent(candidate, result)

	// Extract tool calls using the convenience method.
	extractGeminiFunctionCalls(response.FunctionCalls(), result)

	// Extract usage information.
	if response.UsageMetadata != nil {
		extractGeminiUsage(response.UsageMetadata, result)
	}

	return result, nil
}

// mapGeminiFinishReason maps a Gemini finish reason to our StopReason type.
func mapGeminiFinishReason(reason genai.FinishReason) types.StopReason {
	switch reason {
	case genai.FinishReasonStop:
		return types.StopReasonEndTurn
	case genai.FinishReasonMaxTokens:
		return types.StopReasonMaxTokens
	default:
		return types.StopReasonEndTurn
	}
}

// extractGeminiTextContent extracts text content from a Gemini candidate and adds it to the result.
func extractGeminiTextContent(candidate *genai.Candidate, result *types.Response) {
	if candidate.Content == nil || len(candidate.Content.Parts) == 0 {
		return
	}

	for _, part := range candidate.Content.Parts {
		if part.Text != "" {
			result.Content += part.Text
		}
	}
}

// extractGeminiFunctionCalls extracts function calls and adds them to the result as tool calls.
func extractGeminiFunctionCalls(functionCalls []*genai.FunctionCall, result *types.Response) {
	if len(functionCalls) == 0 {
		return
	}

	result.StopReason = types.StopReasonToolUse
	for _, funcCall := range functionCalls {
		result.ToolCalls = append(result.ToolCalls, types.ToolCall{
			ID:    funcCall.ID,
			Name:  funcCall.Name,
			Input: funcCall.Args,
		})
	}
}

// extractGeminiUsage extracts usage metadata and adds it to the result.
func extractGeminiUsage(metadata *genai.GenerateContentResponseUsageMetadata, result *types.Response) {
	result.Usage = &types.Usage{
		InputTokens: int64(metadata.PromptTokenCount),
		// Gemini reports thinking tokens separately from candidates, but bills them as output.
		OutputTokens:        int64(metadata.CandidatesTokenCount) + int64(metadata.ThoughtsTokenCount),
		TotalTokens:         int64(metadata.TotalTokenCount),
		CacheReadTokens:     int64(metadata.CachedContentTokenCount),
		CacheCreationTokens: 0, // Gemini doesn't separately report cache creation tokens.
	}
}

// GetModel returns the configured model name.
func (c *Client) GetModel() string {
	return c.config.Model
}

// GetMaxTokens returns the configured max tokens.
func (c *Client) GetMaxTokens() int {
	return c.config.MaxTokens
}
