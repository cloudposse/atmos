package tui

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/ai/types"
)

// scriptedAIClient returns a fixed sequence of responses, one per request.
type scriptedAIClient struct {
	mockAIClient
	responses []*types.Response
	calls     int
}

func (c *scriptedAIClient) SendMessageWithSystemPromptAndTools(_ context.Context, _ string, _ string, _ []types.Message, _ []tools.Tool) (*types.Response, error) {
	resp := c.responses[c.calls]
	c.calls++
	return resp, nil
}

func usageOf(input, output int64) *types.Usage {
	return &types.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}
}

func toolUseResponse(content string, usage *types.Usage) *types.Response {
	return &types.Response{
		Content:    content,
		StopReason: types.StopReasonToolUse,
		ToolCalls:  []types.ToolCall{{ID: "call_1", Name: "mock_tool", Input: map[string]interface{}{}}},
		Usage:      usage,
	}
}

func endTurnResponse(content string, usage *types.Usage) *types.Response {
	return &types.Response{Content: content, StopReason: types.StopReasonEndTurn, Usage: usage}
}

func TestHandleToolsResponse_UsageIncludesEveryRequest(t *testing.T) {
	tests := []struct {
		name      string
		responses []*types.Response
		want      *types.Usage
	}{
		{
			name: "tool round then final answer",
			responses: []*types.Response{
				toolUseResponse("Let me check.", usageOf(100, 10)),
				endTurnResponse("Done.", usageOf(200, 20)),
			},
			want: usageOf(300, 30),
		},
		{
			name: "two tool rounds then final answer",
			responses: []*types.Response{
				toolUseResponse("Let me check.", usageOf(100, 10)),
				toolUseResponse("One more check.", usageOf(200, 20)),
				endTurnResponse("Done.", usageOf(400, 40)),
			},
			want: usageOf(700, 70),
		},
		{
			name: "action intent retry that uses tools",
			responses: []*types.Response{
				endTurnResponse("I'll read the file now", usageOf(100, 10)),
				toolUseResponse("", usageOf(200, 20)),
				endTurnResponse("Done.", usageOf(400, 40)),
			},
			want: usageOf(700, 70),
		},
		{
			name: "action intent retry with an empty response",
			responses: []*types.Response{
				endTurnResponse("I'll read the file now", usageOf(100, 10)),
				endTurnResponse("", usageOf(200, 20)),
			},
			want: usageOf(300, 30),
		},
		{
			name: "action intent retry with a nil response",
			responses: []*types.Response{
				endTurnResponse("I'll read the file now", usageOf(100, 10)),
				nil,
			},
			want: usageOf(100, 10),
		},
		{
			name: "follow-up action intent retry that uses tools",
			responses: []*types.Response{
				toolUseResponse("Let me check.", usageOf(100, 10)),
				endTurnResponse("I'll read the file now", usageOf(200, 20)),
				toolUseResponse("", usageOf(400, 40)),
				endTurnResponse("Done.", usageOf(800, 80)),
			},
			want: usageOf(1500, 150),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTool := &MockTool{NameVal: "mock_tool", DescriptionVal: "A mock tool"}
			registry := tools.NewRegistry()
			require.NoError(t, registry.Register(mockTool))
			permChecker := permission.NewChecker(&permission.Config{Mode: permission.ModeAllow}, nil)
			executor := tools.NewExecutor(registry, permChecker, 10*time.Second)

			client := &scriptedAIClient{mockAIClient: mockAIClient{model: "test-model"}, responses: tt.responses}
			model, err := NewChatModel(ChatModelParams{Client: client, Executor: executor})
			require.NoError(t, err)

			msg := model.handleToolsResponse(context.Background(),
				[]types.Message{{Role: types.RoleUser, Content: "Check it"}},
				toolTurn{offered: []tools.Tool{mockTool}})

			resp, ok := msg.(aiResponseMsg)
			require.True(t, ok, "expected aiResponseMsg, got %T", msg)
			assert.Equal(t, len(tt.responses), client.calls)
			assert.Equal(t, tt.want, resp.usage)
		})
	}
}
