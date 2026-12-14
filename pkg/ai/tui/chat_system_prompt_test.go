package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/ai/instructions"
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/skills"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/types"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/schema"
)

// isolateChatHome points HOME and the XDG directories at a temporary directory, so no
// installed skill or user configuration is read and nothing is written to the real home.
func isolateChatHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	return home
}

// systemPromptCall is one recorded SendMessageWithSystemPromptAndTools call.
type systemPromptCall struct {
	systemPrompt string
	atmosMemory  string
	messages     []types.Message
	toolCount    int
}

// newRecordingClient returns a generated mock client that records system-prompt calls. It has
// no SendMessageWithHistory expectation, so the test fails if the history-only path is used.
func newRecordingClient(t *testing.T, calls *[]systemPromptCall) *airegistry.MockClient {
	t.Helper()
	ctrl := gomock.NewController(t)
	client := airegistry.NewMockClient(ctrl)
	client.EXPECT().GetModel().Return("test-model").AnyTimes()
	client.EXPECT().GetMaxTokens().Return(4096).AnyTimes()
	client.EXPECT().
		SendMessageWithSystemPromptAndTools(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, systemPrompt, atmosMemory string, messages []types.Message, availableTools []tools.Tool) (*types.Response, error) {
			*calls = append(*calls, systemPromptCall{systemPrompt, atmosMemory, messages, len(availableTools)})
			return &types.Response{Content: "done", StopReason: types.StopReasonEndTurn}, nil
		}).AnyTimes()
	return client
}

// loadInstructions writes an ATMOS.md file and returns a loaded instructions manager for it.
func loadInstructions(t *testing.T, content string) *instructions.Manager {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ATMOS.md"), []byte(content), 0o600))
	manager := instructions.NewManager(dir, &instructions.Config{Enabled: true, FilePath: "ATMOS.md"})
	_, err := manager.Load(context.Background())
	require.NoError(t, err)
	return manager
}

func TestChatModel_NoToolsSendsSkillPromptAndInstructions(t *testing.T) {
	isolateChatHome(t)

	model, err := NewChatModel(ChatModelParams{
		Client:    &mockAIClient{model: "test-model", maxTokens: 4096},
		MemoryMgr: loadInstructions(t, "Always use the dev stack first."),
	})
	require.NoError(t, err)
	var calls []systemPromptCall
	model.client = newRecordingClient(t, &calls)
	model.currentSkill = &skills.Skill{Name: "reviewer", SystemPrompt: "SKILL-INSTRUCTIONS"}

	msg := model.getAIResponseWithContext("hello", context.Background())()

	assert.Equal(t, aiResponseMsg{content: "done"}, msg)
	require.Len(t, calls, 1, "the system-prompt path is used without tools")
	assert.Contains(t, calls[0].systemPrompt, "SKILL-INSTRUCTIONS")
	assert.Contains(t, calls[0].atmosMemory, "Always use the dev stack first.")
	assert.Zero(t, calls[0].toolCount)
	require.Len(t, calls[0].messages, 1, "ATMOS.md is sent once, as atmosMemory, not also as a history message")
	assert.Equal(t, types.Message{Role: types.RoleUser, Content: "hello"}, calls[0].messages[0])
}

func TestChatModel_NoToolsDefaultPromptDoesNotClaimTools(t *testing.T) {
	isolateChatHome(t)

	model, err := NewChatModel(ChatModelParams{Client: &mockAIClient{model: "test-model", maxTokens: 4096}})
	require.NoError(t, err)
	var calls []systemPromptCall
	model.client = newRecordingClient(t, &calls)
	model.currentSkill = nil

	_ = model.getAIResponseWithContext("hello", context.Background())()

	require.Len(t, calls, 1)
	assert.Contains(t, calls[0].systemPrompt, defaultNoToolsSystemPrompt)
	assert.NotContains(t, calls[0].systemPrompt, "You have access to tools")
	assert.Empty(t, calls[0].atmosMemory, "no instructions manager, no ATMOS.md")
}

func TestChatModel_WithToolsDefaultPromptMentionsTools(t *testing.T) {
	isolateChatHome(t)

	model, _ := newSkillScopeModel(t, nil)
	var calls []systemPromptCall
	model.client = newRecordingClient(t, &calls)

	_ = model.getAIResponseWithContext("hello", context.Background())()

	require.Len(t, calls, 1)
	assert.Contains(t, calls[0].systemPrompt, defaultSystemPrompt)
	assert.Equal(t, 2, calls[0].toolCount)
}

// newSessionManager returns a session manager backed by a temporary SQLite database.
func newSessionManager(t *testing.T) *session.Manager {
	t.Helper()
	storage, err := session.NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	return session.NewManager(storage, t.TempDir(), 10, &schema.AtmosConfiguration{})
}

// skillConfig returns an atmos.yaml AI section with two inline skills.
func skillConfig() *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{AI: schema.AISettings{
		DefaultSkill: "general-helper",
		Skills: map[string]*schema.AISkillConfig{
			"general-helper": {DisplayName: "General", Description: "General help", SystemPrompt: "General."},
			"reviewer":       {DisplayName: "Reviewer", Description: "Reviews changes", SystemPrompt: "Review."},
		},
	}}
}

func TestNewChatModel_RestoresSessionSkill(t *testing.T) {
	isolateChatHome(t)
	manager := newSessionManager(t)
	sess, err := manager.CreateSession(context.Background(), session.CreateSessionParams{
		Name: "review", Model: "test-model", Provider: "anthropic", Skill: "reviewer",
	})
	require.NoError(t, err)

	model, err := NewChatModel(ChatModelParams{
		Client:      &mockAIClient{model: "test-model", maxTokens: 4096},
		AtmosConfig: skillConfig(),
		Manager:     manager,
		Session:     sess,
	})

	require.NoError(t, err)
	require.NotNil(t, model.currentSkill)
	assert.Equal(t, "reviewer", model.currentSkill.Name, "the resumed session keeps its skill")
}

func TestNewChatModel_SessionWithoutSkillUsesDefaultSkill(t *testing.T) {
	isolateChatHome(t)

	for _, skillName := range []string{"", "no-longer-installed"} {
		model, err := NewChatModel(ChatModelParams{
			Client:      &mockAIClient{model: "test-model", maxTokens: 4096},
			AtmosConfig: skillConfig(),
			Session:     &session.Session{ID: "s1", Name: "s1", Skill: skillName},
		})

		require.NoError(t, err)
		require.NotNil(t, model.currentSkill)
		assert.Equal(t, "general-helper", model.currentSkill.Name, "skill %q falls back to the default skill", skillName)
	}
}
