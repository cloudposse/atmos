package tui

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/ai/skills"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/ai/types"
)

// newSkillScopeModel builds a chat model whose executor has a read and a bash mock tool,
// both read-only from the checker's point of view, and records which tools ran.
func newSkillScopeModel(t *testing.T, skill *skills.Skill) (*ChatModel, map[string]bool) {
	t.Helper()
	ran := map[string]bool{}
	registry := tools.NewRegistry()
	for _, name := range []string{"read_file", "execute_bash_command"} {
		toolName := name
		require.NoError(t, registry.Register(&MockTool{
			NameVal: toolName,
			ExecuteFunc: func(context.Context, map[string]interface{}) (*tools.Result, error) {
				ran[toolName] = true
				return &tools.Result{Success: true, Output: "ok"}, nil
			},
		}))
	}

	// Prompt mode with no prompter: a tool that has to prompt is refused.
	checker := permission.NewChecker(&permission.Config{Mode: permission.ModePrompt}, nil)
	executor := tools.NewExecutor(registry, checker, 10*time.Second)

	model, err := NewChatModel(ChatModelParams{Client: &mockAIClient{model: "test-model", maxTokens: 4096}, Executor: executor})
	require.NoError(t, err)
	model.currentSkill = skill
	return model, ran
}

func toolNames(list []tools.Tool) []string {
	names := make([]string, 0, len(list))
	for _, tool := range list {
		names = append(names, tool.Name())
	}
	return names
}

func TestChatModel_AvailableTools_FollowsSkillAllowedTools(t *testing.T) {
	model, _ := newSkillScopeModel(t, &skills.Skill{Name: "auditor", AllowedTools: []string{"read_file"}})
	assert.Equal(t, []string{"read_file"}, toolNames(model.availableTools(model.toolScope())))

	model, _ = newSkillScopeModel(t, &skills.Skill{Name: "general"})
	assert.ElementsMatch(t, []string{"read_file", "execute_bash_command"}, toolNames(model.availableTools(model.toolScope())),
		"a skill with no allowed tools offers every tool")

	model, _ = newSkillScopeModel(t, nil)
	assert.ElementsMatch(t, []string{"read_file", "execute_bash_command"}, toolNames(model.availableTools(model.toolScope())),
		"no active skill offers every tool")
}

func TestChatModel_AvailableTools_NilExecutor(t *testing.T) {
	model, _ := newSkillScopeModel(t, &skills.Skill{AllowedTools: []string{"read_file"}})
	model.executor = nil
	assert.Empty(t, model.availableTools(model.toolScope()))
}

func TestChatModel_ExecuteToolCalls_SkillAllowedTools(t *testing.T) {
	calls := []types.ToolCall{{Name: "read_file", ID: "1"}, {Name: "execute_bash_command", ID: "2"}}

	model, ran := newSkillScopeModel(t, &skills.Skill{Name: "auditor", AllowedTools: []string{"read_file"}})
	results := model.executeToolCalls(context.Background(), calls, model.toolScope())

	require.Len(t, results, 2)
	assert.True(t, results[0].Success)
	assert.False(t, results[1].Success)
	assert.ErrorIs(t, results[1].Error, errUtils.ErrAIToolNotInSkill)
	assert.True(t, ran["read_file"])
	assert.False(t, ran["execute_bash_command"], "a tool outside the skill's allowed tools must not run")

	// Negative path: a skill without allowed tools runs both.
	model, ran = newSkillScopeModel(t, &skills.Skill{Name: "general"})
	results = model.executeToolCalls(context.Background(), calls, model.toolScope())
	require.Len(t, results, 2)
	assert.True(t, results[0].Success)
	assert.True(t, results[1].Success)
	assert.True(t, ran["execute_bash_command"])
}

func TestChatModel_ExecuteToolCalls_SkillRestrictedTools(t *testing.T) {
	calls := []types.ToolCall{{Name: "read_file", ID: "1"}}

	model, ran := newSkillScopeModel(t, &skills.Skill{Name: "careful", RestrictedTools: []string{"read_file"}})
	results := model.executeToolCalls(context.Background(), calls, model.toolScope())

	require.Len(t, results, 1)
	assert.False(t, results[0].Success)
	assert.ErrorIs(t, results[0].Error, errUtils.ErrAINoPrompter, "a skill-restricted tool must ask for confirmation")
	assert.False(t, ran["read_file"])

	// Negative path: the same tool is not restricted by a skill that does not list it.
	model, ran = newSkillScopeModel(t, &skills.Skill{Name: "careful", RestrictedTools: []string{"edit_file"}})
	results = model.executeToolCalls(context.Background(), calls, model.toolScope())
	require.Len(t, results, 1)
	assert.True(t, results[0].Success)
	assert.True(t, ran["read_file"])
}

func TestChatModel_SkillPromptSentWhenSkillFiltersEveryTool(t *testing.T) {
	model, _ := newSkillScopeModel(t, &skills.Skill{Name: "searcher", SystemPrompt: "SKILL-INSTRUCTIONS", AllowedTools: []string{"web_search"}})
	var systemPrompts []string
	var toolCounts []int
	historyCalls := 0
	ctrl := gomock.NewController(t)
	client := airegistry.NewMockClient(ctrl)
	client.EXPECT().GetModel().Return("test-model").AnyTimes()
	client.EXPECT().GetMaxTokens().Return(4096).AnyTimes()
	client.EXPECT().
		SendMessageWithSystemPromptAndTools(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, systemPrompt, _ string, _ []types.Message, availableTools []tools.Tool) (*types.Response, error) {
			systemPrompts = append(systemPrompts, systemPrompt)
			toolCounts = append(toolCounts, len(availableTools))
			return &types.Response{Content: "done", StopReason: types.StopReasonEndTurn}, nil
		}).AnyTimes()
	client.EXPECT().
		SendMessageWithHistory(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, []types.Message) (string, error) {
			historyCalls++
			return "done", nil
		}).AnyTimes()
	model.client = client
	require.Empty(t, model.availableTools(model.toolScope()), "the skill allows only a tool that is not registered")

	msg := model.getAIResponseWithContext("hello", context.Background())()

	assert.IsType(t, aiResponseMsg{}, msg)
	require.Len(t, systemPrompts, 1, "the system-prompt path is used")
	assert.Contains(t, systemPrompts[0], "SKILL-INSTRUCTIONS")
	assert.Equal(t, []int{0}, toolCounts, "disallowed tools are not restored")
	assert.Zero(t, historyCalls)
}

// TestChatModel_TurnKeepsSkillScopeAcrossSkillSwitch verifies that a turn is authorized by the
// skill that was active when it started: a session or skill switch that lands while the turn is
// running does not widen which tools the turn may run.
func TestChatModel_TurnKeepsSkillScopeAcrossSkillSwitch(t *testing.T) {
	model, ran := newSkillScopeModel(t, &skills.Skill{Name: "auditor", AllowedTools: []string{"read_file"}})
	var offered [][]string
	calls := 0
	ctrl := gomock.NewController(t)
	client := airegistry.NewMockClient(ctrl)
	client.EXPECT().GetModel().Return("test-model").AnyTimes()
	client.EXPECT().GetMaxTokens().Return(4096).AnyTimes()
	client.EXPECT().
		SendMessageWithSystemPromptAndTools(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _ string, _ []types.Message, availableTools []tools.Tool) (*types.Response, error) {
			calls++
			offered = append(offered, toolNames(availableTools))
			if calls == 1 {
				// A pending session switch replaces the active skill before the tool runs.
				model.currentSkill = &skills.Skill{Name: "general"}
				return &types.Response{
					StopReason: types.StopReasonToolUse,
					ToolCalls:  []types.ToolCall{{ID: "1", Name: "execute_bash_command", Input: map[string]interface{}{}}},
				}, nil
			}
			return &types.Response{Content: "done", StopReason: types.StopReasonEndTurn}, nil
		}).AnyTimes()
	model.client = client

	cmd := model.getAIResponseWithContext("hello", context.Background())
	msg := cmd()

	assert.IsType(t, aiResponseMsg{}, msg)
	assert.False(t, ran["execute_bash_command"], "a tool outside the turn's skill must not run after a skill switch")
	require.Len(t, offered, 2)
	assert.Equal(t, []string{"read_file"}, offered[0])
	assert.Equal(t, []string{"read_file"}, offered[1], "follow-up requests keep the turn's tool list")
}
