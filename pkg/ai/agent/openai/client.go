package openai

import (
	"context"
	"strings"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/agent/base"
	"github.com/cloudposse/atmos/pkg/ai/agent/base/openaicompat"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// ProviderName is the name of this provider for configuration lookup.
	ProviderName = "openai"
	// DefaultMaxTokens is the default maximum number of tokens in AI responses.
	DefaultMaxTokens = 4096
	// DefaultModel is the default OpenAI model.
	DefaultModel = "gpt-6-luna"
	// DefaultAPIKeyEnvVar is the default environment variable name for the API key (used in error hints).
	DefaultAPIKeyEnvVar = "OPENAI_API_KEY"

	// The gpt-6-luna model accepts function calls in Chat Completions only with this reasoning effort. Its
	// default effort is medium. Other models are not changed: some reject the value.
	noReasoningModelPrefix = "gpt-6-luna"
	noReasoningEffort      = "none"

	// The finish reason of a response that reached the token limit.
	finishReasonLength = "length"
)

// Client provides a simplified interface to the OpenAI API for Atmos.
type Client struct {
	client *openai.Client
	config *base.Config
}

// NewClient creates a new OpenAI client from Atmos configuration.
func NewClient(atmosConfig *schema.AtmosConfiguration) (*Client, error) {
	defer perf.Track(atmosConfig, "openai.NewClient")()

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

	// Create OpenAI client with timeout matching atmos config.
	requestTimeout := base.DefaultRequestTimeout
	if atmosConfig != nil && atmosConfig.AI.TimeoutSeconds > 0 {
		requestTimeout = time.Duration(atmosConfig.AI.TimeoutSeconds) * time.Second
	}
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithRequestTimeout(requestTimeout),
		// Do not follow redirects that would send the API key in cleartext.
		option.WithHTTPClient(base.NewProviderHTTPClient(0)),
	}
	// Honor a custom base_url (e.g. a proxy or compatible gateway) when configured.
	if config.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(config.BaseURL))
	}
	client := openai.NewClient(opts...)

	return &Client{
		client: &client,
		config: config,
	}, nil
}

// setToolReasoningEffort turns reasoning off in a request with tools when the model requires it.
func setToolReasoningEffort(params *openai.ChatCompletionNewParams, model string) {
	if len(params.Tools) > 0 && strings.HasPrefix(model, noReasoningModelPrefix) {
		params.ReasoningEffort = noReasoningEffort
	}
}

// checkTokenLimit returns an error when the response has no text because the model used all its output tokens.
// Reasoning tokens count toward the limit, so a reasoning model can reach it before it writes an answer.
func (c *Client) checkTokenLimit(response *openai.ChatCompletion) error {
	if len(response.Choices) == 0 {
		return errUtils.ErrAINoResponseChoices
	}
	choice := &response.Choices[0]
	if choice.FinishReason != finishReasonLength || choice.Message.Content != "" {
		return nil
	}

	return errUtils.Build(errUtils.ErrAITokenLimitReached).
		WithContext("provider", ProviderName).
		WithContext("model", c.config.Model).
		WithContext("max_tokens", c.config.MaxTokens).
		WithHint("Increase ai.providers.openai.max_tokens in atmos.yaml. Reasoning tokens count toward this limit.").
		Err()
}

// extractText returns the text of the first choice in the response.
func (c *Client) extractText(response *openai.ChatCompletion) (string, error) {
	if err := c.checkTokenLimit(response); err != nil {
		return "", err
	}

	return response.Choices[0].Message.Content, nil
}

// parseResponse parses a response to a request that can offer tools. Without tools the model can reason, so
// the answer can be missing.
func (c *Client) parseResponse(response *openai.ChatCompletion, hasTools bool) (*types.Response, error) {
	if !hasTools {
		if err := c.checkTokenLimit(response); err != nil {
			return nil, err
		}
	}

	// Parse response using shared utility.
	return openaicompat.ParseOpenAIResponse(response)
}

// SendMessage sends a message to the AI and returns the response.
func (c *Client) SendMessage(ctx context.Context, message string) (string, error) {
	defer perf.Track(nil, "openai.Client.SendMessage")()

	params := openai.ChatCompletionNewParams{
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage(message),
		},
		Model: c.config.Model,
	}

	// Set the appropriate token limit parameter based on the model.
	openaicompat.SetTokenLimit(&params, c.config.Model, c.config.MaxTokens)

	response, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			Err()
	}

	return c.extractText(response)
}

// SendMessageWithTools sends a message with available tools.
func (c *Client) SendMessageWithTools(ctx context.Context, message string, availableTools []tools.Tool) (*types.Response, error) {
	defer perf.Track(nil, "openai.Client.SendMessageWithTools")()

	// Convert our tools to OpenAI's format using shared utility.
	openaiTools := openaicompat.ConvertToolsToOpenAIFormat(availableTools)

	// Send message with tools.
	params := openai.ChatCompletionNewParams{
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage(message),
		},
		Model: c.config.Model,
		Tools: openaiTools,
	}
	setToolReasoningEffort(&params, c.config.Model)

	// Set the appropriate token limit parameter based on the model.
	openaicompat.SetTokenLimit(&params, c.config.Model, c.config.MaxTokens)

	response, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("tools_count", len(availableTools)).
			Err()
	}

	return c.parseResponse(response, len(openaiTools) > 0)
}

// SendMessageWithHistory sends messages with full conversation history.
func (c *Client) SendMessageWithHistory(ctx context.Context, messages []types.Message) (string, error) {
	defer perf.Track(nil, "openai.Client.SendMessageWithHistory")()

	// Convert messages to OpenAI format using shared utility.
	openaiMessages := openaicompat.ConvertMessagesToOpenAIFormat(messages)

	params := openai.ChatCompletionNewParams{
		Messages: openaiMessages,
		Model:    c.config.Model,
	}

	// Set the appropriate token limit parameter based on the model.
	openaicompat.SetTokenLimit(&params, c.config.Model, c.config.MaxTokens)

	response, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("messages_count", len(messages)).
			Err()
	}

	return c.extractText(response)
}

// SendMessageWithToolsAndHistory sends messages with full conversation history and available tools.
func (c *Client) SendMessageWithToolsAndHistory(ctx context.Context, messages []types.Message, availableTools []tools.Tool) (*types.Response, error) {
	defer perf.Track(nil, "openai.Client.SendMessageWithToolsAndHistory")()

	// Convert messages to OpenAI format using shared utility.
	openaiMessages := openaicompat.ConvertMessagesToOpenAIFormat(messages)

	// Convert tools to OpenAI format using shared utility.
	openaiTools := openaicompat.ConvertToolsToOpenAIFormat(availableTools)

	params := openai.ChatCompletionNewParams{
		Messages: openaiMessages,
		Model:    c.config.Model,
		Tools:    openaiTools,
	}
	setToolReasoningEffort(&params, c.config.Model)

	// Set the appropriate token limit parameter based on the model.
	openaicompat.SetTokenLimit(&params, c.config.Model, c.config.MaxTokens)

	response, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, errUtils.Build(errUtils.ErrAISendMessage).
			WithCause(err).
			WithContext("provider", ProviderName).
			WithContext("model", c.config.Model).
			WithContext("messages_count", len(messages)).
			WithContext("tools_count", len(availableTools)).
			Err()
	}

	return c.parseResponse(response, len(openaiTools) > 0)
}

// SendMessageWithSystemPromptAndTools sends messages with system prompt, conversation history, and available tools.
// For OpenAI, caching happens automatically (no explicit cache control needed).
// The system prompt and atmosMemory are prepended as system messages.
func (c *Client) SendMessageWithSystemPromptAndTools(
	ctx context.Context,
	systemPrompt string,
	atmosMemory string,
	messages []types.Message,
	availableTools []tools.Tool,
) (*types.Response, error) {
	defer perf.Track(nil, "openai.Client.SendMessageWithSystemPromptAndTools")()

	// Build messages with system prompts prepended using shared utility.
	systemMessages := base.PrependSystemMessages(systemPrompt, atmosMemory, messages)

	// Call existing method with system messages prepended.
	// OpenAI automatically caches repeated content (>= 1024 tokens) with 50% discount.
	return c.SendMessageWithToolsAndHistory(ctx, systemMessages, availableTools)
}

// GetModel returns the configured model name.
func (c *Client) GetModel() string {
	return c.config.Model
}

// GetMaxTokens returns the configured max tokens.
func (c *Client) GetMaxTokens() int {
	return c.config.MaxTokens
}
