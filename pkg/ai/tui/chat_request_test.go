package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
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
func isolateChatHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	homedir.Reset()
	t.Cleanup(homedir.Reset)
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

// compactConfig returns a configuration that compacts half of an 8-message history.
func compactConfig(enabled bool) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{AI: schema.AISettings{
		MaxHistoryMessages: 10,
		Sessions: schema.AISessionSettings{
			Enabled: true,
			AutoCompact: schema.AIAutoCompactConfig{
				Enabled:          enabled,
				TriggerThreshold: 0.5,
				CompactRatio:     0.5,
				PreserveRecent:   2,
				UseAISummary:     false, // Never call a provider to summarize.
			},
		},
	}}
}

// newCompactChatModel builds a chat model with a persisted session of eight messages.
func newCompactChatModel(t *testing.T, atmosConfig *schema.AtmosConfiguration) (*ChatModel, *[]systemPromptCall) {
	t.Helper()
	model, calls, _ := newStoredChatModel(t, atmosConfig)
	return model, calls
}

// newStoredChatModel is newCompactChatModel that also returns the storage of the session.
func newStoredChatModel(t *testing.T, atmosConfig *schema.AtmosConfiguration) (*ChatModel, *[]systemPromptCall, *session.SQLiteStorage) {
	t.Helper()
	isolateChatHome(t)
	storage, err := session.NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	manager := session.NewManager(storage, t.TempDir(), 10, atmosConfig)

	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, session.CreateSessionParams{Name: "long", Model: "test-model", Provider: "anthropic"})
	require.NoError(t, err)
	for i := 1; i <= 8; i++ {
		role := session.RoleUser
		if i%2 == 0 {
			role = session.RoleAssistant
		}
		require.NoError(t, manager.AddMessage(ctx, sess.ID, role, fmt.Sprintf("message %d", i)))
	}

	model, err := NewChatModel(ChatModelParams{
		Client:      &mockAIClient{model: "test-model", maxTokens: 4096},
		AtmosConfig: atmosConfig,
		Manager:     manager,
		Session:     sess,
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(model.messages), 8, "the session history is loaded")

	calls := &[]systemPromptCall{}
	model.client = newRecordingClient(t, calls)
	return model, calls, storage
}

func TestChatModel_AutoCompactRunsInChat(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(true))

	_ = model.getAIResponseWithContext("hello", context.Background())()

	require.Len(t, *calls, 1)
	messages := (*calls)[0].messages
	require.Len(t, messages, 6, "summary + 4 recent messages + the new message")
	assert.Equal(t, types.RoleUser, messages[0].Role, "Anthropic rejects a conversation that starts with an assistant message")
	assert.Contains(t, messages[0].Content, "SUMMARY OF EARLIER CONVERSATION")
	assert.Contains(t, messages[0].Content, "message 1")
	assert.Equal(t, "message 5", messages[1].Content, "compacted messages are not sent verbatim")
	assert.Equal(t, "message 8", messages[4].Content)
	assert.Equal(t, "hello", messages[5].Content)

	// The stored history is compacted too.
	active, err := model.manager.GetMessagesWithCompaction(context.Background(), model.sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, active, 5)
	summaryCount := 0
	for _, msg := range active {
		if msg.IsSummary {
			summaryCount++
		}
	}
	assert.Equal(t, 1, summaryCount)
}

func TestChatModel_AutoCompactDisabledSendsFullHistory(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(false))

	_ = model.getAIResponseWithContext("hello", context.Background())()

	require.Len(t, *calls, 1)
	messages := (*calls)[0].messages
	require.Len(t, messages, 9)
	assert.Equal(t, "message 1", messages[0].Content)
	assert.Equal(t, "hello", messages[8].Content)
}

func TestChatModel_AutoCompactNeedsSession(t *testing.T) {
	t.Parallel()

	model := &ChatModel{atmosConfig: compactConfig(true)}

	assert.Empty(t, model.runAutoCompact(context.Background(), nil))
}

// TestChatModel_AutoCompactStorageFailureSkipsCompaction verifies a session storage failure
// skips auto-compact for the turn: no summaries and no replaced messages, so the full in-memory
// history is sent.
func TestChatModel_AutoCompactStorageFailureSkipsCompaction(t *testing.T) {
	model, _ := newCompactChatModel(t, compactConfig(true))
	require.NoError(t, model.manager.Close())

	assert.Empty(t, model.runAutoCompact(context.Background(), nil))
}

// TestChatModel_AutoCompactMatchesArchivedMessagesByIdentity verifies compacted messages are
// removed from the request by identity, not by position: a chat message whose save failed
// (never stored) is still sent, and messages stored in a different order than shown are
// removed exactly once each.
func TestChatModel_AutoCompactMatchesArchivedMessagesByIdentity(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(true))
	provider := model.getCurrentProvider()

	// A message whose save failed is only in memory, before every stored message.
	unsaved := ChatMessage{Role: roleUser, Content: "unsaved question", Provider: provider}
	model.messages = append([]ChatMessage{unsaved}, model.messages...)
	// Messages 1 and 2 are shown in the opposite order of storage.
	model.messages[1], model.messages[2] = model.messages[2], model.messages[1]

	_ = model.getAIResponseWithContext("hello", context.Background())()

	require.Len(t, *calls, 1)
	var contents []string
	for _, msg := range (*calls)[0].messages {
		contents = append(contents, msg.Content)
	}
	require.Len(t, contents, 7, "unsaved + summary + 4 recent + new message")
	assert.Equal(t, "unsaved question", contents[0], "the summary takes the place of the messages it replaces")
	assert.Contains(t, contents[1], "SUMMARY OF EARLIER CONVERSATION")
	assert.Equal(t, []string{"message 5", "message 6", "message 7", "message 8", "hello"}, contents[2:])
}

// requestContents returns the message texts of the only provider request.
func requestContents(t *testing.T, calls *[]systemPromptCall) []string {
	t.Helper()
	require.Len(t, *calls, 1)
	contents := make([]string, 0, len((*calls)[0].messages))
	for _, msg := range (*calls)[0].messages {
		contents = append(contents, msg.Content)
	}
	return contents
}

// TestChatModel_AutoCompactKeepsUnsavedMessageWithArchivedText verifies a message that was never
// stored is sent even when an archived message has the same role and text.
func TestChatModel_AutoCompactKeepsUnsavedMessageWithArchivedText(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(true))
	provider := model.getCurrentProvider()

	// Both are only in memory; the first has the text of stored message 1.
	model.messages = append([]ChatMessage{
		{Role: roleUser, Content: "message 1", Provider: provider},
		{Role: roleUser, Content: "unsaved question", Provider: provider},
	}, model.messages...)

	_ = model.getAIResponseWithContext("hello", context.Background())()

	contents := requestContents(t, calls)
	require.Len(t, contents, 8)
	assert.Equal(t, []string{"message 1", "unsaved question"}, contents[:2], "the unsaved messages keep their place")
	assert.Contains(t, contents[2], "SUMMARY OF EARLIER CONVERSATION")
	assert.Equal(t, []string{"message 5", "message 6", "message 7", "message 8", "hello"}, contents[3:], "only the stored ones are replaced")
}

// TestChatModel_AddMessageRecordsStorageID verifies a message added in the chat gets the ID
// it is stored under, so a later compaction can replace it.
func TestChatModel_AddMessageRecordsStorageID(t *testing.T) {
	model, _ := newCompactChatModel(t, compactConfig(true))

	model.addMessage(roleUser, "added in chat")
	added := model.messages[len(model.messages)-1]
	require.NotNil(t, added.save)
	require.Eventually(t, func() bool { return added.save.storageID() != 0 }, 5*time.Second, 5*time.Millisecond)

	stored, err := model.manager.GetMessages(context.Background(), model.sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, stored, 9)
	byID := map[int64]string{}
	for _, msg := range stored {
		byID[msg.ID] = msg.Content
	}
	assert.Equal(t, "added in chat", byID[added.save.storageID()])

	// A message that is never stored has no ID.
	model.addMessage(roleSystem, "status")
	assert.Nil(t, model.messages[len(model.messages)-1].save)
}

// TestChatModel_TurnSendsConversationFromItsStart verifies a turn sends the conversation as it
// was when the turn started: the UI keeps adding messages while the request is prepared.
func TestChatModel_TurnSendsConversationFromItsStart(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(false))

	turn := model.getAIResponseWithContext("hello", context.Background())
	model.messages[0].Content = "changed later"
	model.messages = append(model.messages, ChatMessage{Role: roleUser, Content: "added later", Provider: model.getCurrentProvider()})
	_ = turn()

	contents := requestContents(t, calls)
	require.Len(t, contents, 9)
	assert.Equal(t, "message 1", contents[0])
	assert.Equal(t, "message 8", contents[7])
	assert.Equal(t, "hello", contents[8])
}

// TestChatModel_CompactionKeepsInputLocked verifies a finished or failed compaction does not
// unlock input while the turn's request is still running: switching sessions then would add the
// response to the wrong session. The turn's response unlocks it.
func TestChatModel_CompactionKeepsInputLocked(t *testing.T) {
	for _, stage := range []string{"completed", "failed"} {
		t.Run(stage, func(t *testing.T) {
			model, _ := newCompactChatModel(t, compactConfig(true))
			model.isLoading = true

			require.True(t, model.handleCompactStatus(compactStatusMsg{stage: "starting", messageCount: 4}))
			require.True(t, model.handleCompactStatus(compactStatusMsg{stage: stage, messageCount: 4}))

			assert.True(t, model.isLoading)
			_, _ = model.Update(tea.KeyMsg{Type: tea.KeyCtrlL})
			assert.Equal(t, viewModeChat, model.currentView, "sessions cannot be switched during a turn")

			_, _ = model.Update(aiResponseMsg{content: "done"})
			assert.False(t, model.isLoading, "the response ends the turn")
		})
	}
}

// runSentTurn sends a chat message the way the UI does and runs the turn's request.
func runSentTurn(t *testing.T, model *ChatModel, content string) {
	t.Helper()
	handled, cmd := model.handleSendMessage(sendMessageMsg(content))
	require.True(t, handled)
	require.NotNil(t, cmd)
	batch, ok := cmd().(tea.BatchMsg)
	require.True(t, ok, "sending starts the spinner and the request")
	for _, command := range batch {
		_ = command()
	}
}

// TestChatModel_SendsCurrentMessageOnce verifies a message sent in the chat reaches the provider
// once, after the conversation before it, and that sending the same text again in a later turn
// keeps both messages.
func TestChatModel_SendsCurrentMessageOnce(t *testing.T) {
	for _, autoCompact := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto-compact %t", autoCompact), func(t *testing.T) {
			model, calls := newCompactChatModel(t, compactConfig(autoCompact))

			runSentTurn(t, model, "hello")
			contents := requestContents(t, calls)
			require.Greater(t, len(contents), 2)
			assert.Equal(t, []string{"message 8", "hello"}, contents[len(contents)-2:])
			assert.NotContains(t, contents[:len(contents)-1], "hello")
			assert.Equal(t, "hello", model.messages[len(model.messages)-1].Content, "the message is shown in the chat")

			*calls = nil
			runSentTurn(t, model, "hello")
			contents = requestContents(t, calls)
			require.Greater(t, len(contents), 3)
			assert.Equal(t, []string{"message 8", "hello", "hello"}, contents[len(contents)-3:])
		})
	}
}

// TestChatModel_AutoCompactWaitsForPendingSaves verifies a turn waits for the messages that are
// still being saved before it compacts: a stored message whose storage ID is not known yet would
// be sent together with its summary. A message whose save failed is still sent.
func TestChatModel_AutoCompactWaitsForPendingSaves(t *testing.T) {
	model, calls := newCompactChatModel(t, compactConfig(true))
	storageID := model.messages[0].save.storageID()
	require.Positive(t, storageID)
	pending, failing := newMessageSave(), newMessageSave()
	model.messages[0].save = pending
	model.messages = append(model.messages, ChatMessage{Role: roleUser, Content: "not stored", Provider: model.getCurrentProvider(), save: failing})

	turn := model.getAIResponseWithContext("hello", context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = turn()
	}()
	select {
	case <-done:
		t.Fatal("the turn did not wait for the pending saves")
	case <-time.After(50 * time.Millisecond):
	}
	pending.finish(storageID)
	failing.finish(0)
	<-done

	contents := requestContents(t, calls)
	require.NotEmpty(t, contents)
	assert.Equal(t, []string{"message 5", "message 6", "message 7", "message 8", "not stored", "hello"}, contents[1:])

	// A canceled turn does not wait.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	waitForSaves(ctx, []ChatMessage{{save: newMessageSave()}})
}

// newProviderTestConfig returns a configuration with several providers and a default one.
func newProviderTestConfig(defaultProvider string) *schema.AtmosConfiguration {
	atmosConfig := compactConfig(false)
	atmosConfig.AI.DefaultProvider = defaultProvider
	atmosConfig.AI.Providers = map[string]*schema.AIProviderConfig{"anthropic": nil, testSwitchProvider: nil, testFailingProvider: nil}
	return atmosConfig
}

// TestNewChatModel_OtherProviderDoesNotGetSessionHistory verifies a session resumed with another
// provider's client shows its messages but does not send them to that provider.
func TestNewChatModel_OtherProviderDoesNotGetSessionHistory(t *testing.T) {
	model, calls := newCompactChatModel(t, newProviderTestConfig(testSwitchProvider))

	require.Len(t, model.messages, 9, "the history and a notice")
	notice := model.messages[8]
	assert.Equal(t, roleSystem, notice.Role)
	assert.Contains(t, notice.Content, "anthropic")
	assert.Contains(t, notice.Content, testSwitchProvider)

	_ = model.getAIResponseWithContext("hello", context.Background())()
	assert.Equal(t, []string{"hello"}, requestContents(t, calls))
}

// TestSwitchSession_UsesSessionProvider verifies switching to a session of another provider also
// switches the client. When that provider is not available, the chat keeps its client, which
// does not get the session's messages.
func TestSwitchSession_UsesSessionProvider(t *testing.T) {
	tests := []struct {
		provider string
		want     string
		history  int
		shown    int
	}{
		{testSwitchProvider, testSwitchProvider, 1, 1},
		{testFailingProvider, "anthropic", 0, 2},
		{"anthropic", "anthropic", 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			atmosConfig := newProviderTestConfig("anthropic")
			model, _ := newCompactChatModel(t, atmosConfig)
			model.clientFactory = fakeClientFactory
			current := model.client
			ctx := context.Background()
			other, err := model.manager.CreateSession(ctx, session.CreateSessionParams{Name: "other", Model: "m", Provider: tt.provider})
			require.NoError(t, err)
			require.NoError(t, model.manager.AddMessage(ctx, other.ID, roleUser, "other question"))

			msg, ok := model.switchSession(other)().(sessionSwitchedMsg)
			require.True(t, ok)
			require.NoError(t, msg.err)
			model.handleSessionSwitched(&msg)

			assert.Equal(t, other.ID, model.sess.ID)
			assert.Equal(t, tt.want, model.getCurrentProvider())
			assert.Equal(t, tt.want, atmosConfig.AI.DefaultProvider)
			assert.Equal(t, tt.want == testSwitchProvider, model.client != current, "the client changes with the provider")
			assert.Len(t, model.buildFilteredMessages(), tt.history)
			assert.Len(t, model.messages, tt.shown)
		})
	}
}

// TestChatModel_AutoCompactKeepsConversationOrder verifies a summary is sent at its place in the
// conversation, also when archived messages without a summary come before it, and that the
// history limit drops the oldest messages but no summary.
func TestChatModel_AutoCompactKeepsConversationOrder(t *testing.T) {
	recent := []string{"message 6", "message 7", "message 8", "hello"}
	tests := []struct {
		limit int
		want  []string
	}{
		{0, []string{"message 1", "message 2", "summary 3-5"}},
		{4, []string{"message 2", "summary 3-5"}},
		{3, []string{"summary 3-5"}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("limit %d", tt.limit), func(t *testing.T) {
			model, calls, storage := newStoredChatModel(t, compactConfig(true))
			model.maxHistoryMessages = tt.limit
			ctx := context.Background()
			ids := make([]int64, 0, 5)
			for _, msg := range model.messages[:5] {
				ids = append(ids, msg.save.storageID())
			}
			// An earlier version summarized messages 1-4, and later 3-5 again.
			start := time.Now()
			require.NoError(t, storage.StoreSummary(ctx, &session.Summary{
				ID: "old", SessionID: model.sess.ID, OriginalMessageIDs: ids[:4], SummaryContent: "summary 1-4", CompactedAt: start,
			}))
			require.NoError(t, storage.StoreSummary(ctx, &session.Summary{
				ID: "new", SessionID: model.sess.ID, OriginalMessageIDs: ids[2:], SummaryContent: "summary 3-5", CompactedAt: start.Add(time.Minute),
			}))
			require.NoError(t, storage.ArchiveMessages(ctx, ids))

			_ = model.getAIResponseWithContext("hello", ctx)()

			contents := requestContents(t, calls)
			for i := range contents {
				contents[i] = strings.TrimPrefix(contents[i], "SUMMARY OF EARLIER CONVERSATION:\n\n")
			}
			assert.Equal(t, append(tt.want, recent...), contents)
		})
	}
}

// TestChatModel_FallbackProviderGetsNoSummary verifies auto-compact does not run while the chat
// uses another provider than the session's: the messages are neither summarized by that provider
// nor sent to it as a summary.
func TestChatModel_FallbackProviderGetsNoSummary(t *testing.T) {
	atmosConfig := newProviderTestConfig(testSwitchProvider)
	atmosConfig.AI.Sessions.AutoCompact.Enabled = true
	model, calls, storage := newStoredChatModel(t, atmosConfig)
	require.True(t, model.usesFallbackProvider())

	_ = model.getAIResponseWithContext("hello", context.Background())()

	assert.Equal(t, []string{"hello"}, requestContents(t, calls))
	summaries, err := storage.GetSummaries(context.Background(), model.sess.ID)
	require.NoError(t, err)
	assert.Empty(t, summaries, "the session is not compacted")
}

// TestChatModel_TurnKeepsSessionAndClient verifies session and provider changes that arrive during
// a turn are applied when it ends: its requests go to the client it started with, and its
// response is added to the session it started in.
func TestChatModel_TurnKeepsSessionAndClient(t *testing.T) {
	newClient := &mockAIClient{model: testSwitchProviderModel, maxTokens: 4096}
	other := &session.Session{ID: "other", Name: "other", Provider: testSwitchProvider}
	tests := []struct {
		name string
		msg  func(sess *session.Session) tea.Msg
		want string // The session after the turn; empty when there is none.
	}{
		{"provider switched", func(*session.Session) tea.Msg {
			return providerSwitchedMsg{provider: testSwitchProvider, newClient: newClient}
		}, "long"},
		{"session switched", func(*session.Session) tea.Msg {
			return sessionSwitchedMsg{session: other, client: newClient}
		}, "other"},
		{"session created", func(*session.Session) tea.Msg {
			return sessionCreatedMsg{session: other, client: newClient}
		}, "other"},
		{"session deleted", func(sess *session.Session) tea.Msg {
			return sessionDeletedMsg{sessionID: sess.ID}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, calls := newCompactChatModel(t, newProviderTestConfig("anthropic"))
			sess, client := model.sess, model.client
			_, request := model.handleSendMessage("hello")
			require.NotNil(t, request)

			_, _ = model.Update(tt.msg(sess))
			assert.Same(t, sess, model.sess)
			assert.Equal(t, client, model.client)
			assert.Equal(t, "anthropic", model.atmosConfig.AI.DefaultProvider)

			batch, ok := request().(tea.BatchMsg)
			require.True(t, ok)
			for _, command := range batch {
				if response, ok := command().(aiResponseMsg); ok {
					_, _ = model.Update(response)
				}
			}

			require.Len(t, *calls, 1, "the turn used its own client")
			if tt.want == "" {
				assert.Nil(t, model.sess)
				return
			}
			assert.Equal(t, tt.want, model.sess.Name)
			assert.Equal(t, newClient, model.client)
			assert.Empty(t, model.transitions)
			require.Eventually(t, func() bool {
				stored, err := model.manager.GetMessages(context.Background(), sess.ID, 0)
				return err == nil && len(stored) == 10
			}, 5*time.Second, 10*time.Millisecond, "the question and the response are stored in the turn's session")
		})
	}
}

// TestSessionChange_RepeatedWhenProviderChanged verifies a session that was going to keep the
// chat's client gets a client for its own provider when another change replaced that client
// before the session was applied.
func TestSessionChange_RepeatedWhenProviderChanged(t *testing.T) {
	for _, change := range []string{"switched", "created"} {
		t.Run(change, func(t *testing.T) {
			model, _ := newCreateSessionTestModel(t)
			ctx := context.Background()
			other, err := model.manager.CreateSession(ctx, session.CreateSessionParams{Name: "other", Model: "m", Provider: testSwitchProvider})
			require.NoError(t, err)

			var pending tea.Cmd
			if change == "created" {
				selectCreateProvider(t, model, "mine", "anthropic")
				pending = model.submitCreateSession()
			} else {
				mine, err := model.manager.CreateSession(ctx, session.CreateSessionParams{Name: "mine", Model: "m", Provider: "anthropic"})
				require.NoError(t, err)
				pending = model.switchSession(mine)
			}
			result := pending()
			_, _ = model.Update(model.switchSession(other)())
			require.Equal(t, testSwitchProvider, model.getCurrentProvider())

			cmd := model.handleTransition(result)
			require.NotNil(t, cmd, "the change is repeated")
			assert.Equal(t, "other", model.sess.Name, "the session is not used with another provider's client")
			assert.Nil(t, model.handleTransition(cmd()))

			assert.Equal(t, "mine", model.sess.Name)
			assert.Equal(t, "anthropic", model.getCurrentProvider())
			assert.Equal(t, "anthropic", model.atmosConfig.AI.DefaultProvider)
			assert.False(t, model.usesFallbackProvider())
			assert.Equal(t, viewModeChat, model.currentView)
		})
	}
}

// TestApplyPendingTransitions_ReturnsCommands verifies a change applied after the turn can start a
// command, such as reloading the session list after a deletion.
func TestApplyPendingTransitions_ReturnsCommands(t *testing.T) {
	model, _ := newCreateSessionTestModel(t)
	assert.Nil(t, model.applyPendingTransitions(), "nothing arrived during the turn")

	model.isLoading = true
	assert.Nil(t, model.handleTransition(sessionDeletedMsg{sessionID: "gone"}))
	model.isLoading = false

	assert.NotNil(t, model.applyPendingTransitions())
	assert.Empty(t, model.transitions)
}

// TestRepeatedSwitch_LaterChangesWait verifies changes that arrive after a session switch that has
// to be repeated wait for its result, so the last selected session stays selected, also when
// a turn starts while the switch is repeated.
func TestRepeatedSwitch_LaterChangesWait(t *testing.T) {
	for _, duringTurn := range []bool{false, true} {
		t.Run(fmt.Sprintf("result during a turn %t", duringTurn), func(t *testing.T) {
			model, _ := newCreateSessionTestModel(t)
			ctx := context.Background()
			results := make([]tea.Msg, 0, 3)
			for _, s := range []struct{ name, provider string }{
				{"B", testSwitchProvider}, {"A", "anthropic"}, {"C", testSwitchProvider},
			} {
				sess, err := model.manager.CreateSession(ctx, session.CreateSessionParams{Name: s.name, Model: "m", Provider: s.provider})
				require.NoError(t, err)
				results = append(results, model.switchSession(sess)())
			}
			model.isLoading = true
			for _, result := range results {
				require.Nil(t, model.handleTransition(result))
			}
			model.isLoading = false

			repeat := model.applyPendingTransitions()
			require.NotNil(t, repeat)
			assert.Equal(t, "B", model.sess.Name, "C waits for A")

			model.isLoading = duringTurn
			_, _ = model.Update(repeat())
			if duringTurn {
				assert.Equal(t, "B", model.sess.Name, "the turn keeps its session")
				_, _ = model.Update(aiResponseMsg{content: "done"})
			}

			assert.Equal(t, "C", model.sess.Name)
			assert.Equal(t, testSwitchProvider, model.getCurrentProvider())
			assert.Empty(t, model.transitions)
			assert.False(t, model.repeatingSwitch)
		})
	}
}

// TestPlaceSummaries_OrdersByChatPosition verifies summaries follow the order of the chat when the
// messages were stored in another order, so a message that is not stored keeps its place, and that
// a summary of messages the chat does not have stays after the summary or message stored before it.
func TestPlaceSummaries_OrdersByChatPosition(t *testing.T) {
	conversation := []ChatMessage{
		{Role: roleUser, Content: "A", save: savedMessage(2)},
		{Role: roleUser, Content: "unsaved", save: savedMessage(0)},
		{Role: roleUser, Content: "B", save: savedMessage(1)},
		{Role: roleUser, Content: "C", save: savedMessage(3)},
	}
	compacted := compactedHistory{
		archived: map[int64]bool{1: true, 2: true},
		combined: []*session.Message{
			{Content: "summary B", Summarizes: []int64{1}, IsSummary: true},
			{Content: "summary of others", Summarizes: []int64{9}, IsSummary: true},
			{Content: "summary A", Summarizes: []int64{2}, IsSummary: true},
			{ID: 3, Content: "C"},
			{ID: 12, Content: "message of others"},
			{Content: "later summary of others", Summarizes: []int64{10, 11}, IsSummary: true},
		},
	}
	history := []types.Message{{Role: roleUser, Content: "unsaved"}, {Role: roleUser, Content: "C"}}

	contents := make([]string, 0, 5)
	for _, msg := range compacted.merge(conversation, "", history) {
		contents = append(contents, msg.Content)
	}

	assert.Equal(t, []string{"summary A", "unsaved", "summary B", "summary of others", "C", "later summary of others"}, contents)
}

// TestSwitchSession_CurrentSessionKeepsLiveMessages verifies selecting the session the chat already
// has, with messages loaded before a turn that completed since, keeps that turn. Selecting another
// session still replaces the messages.
func TestSwitchSession_CurrentSessionKeepsLiveMessages(t *testing.T) {
	model, calls := newCompactChatModel(t, newProviderTestConfig("anthropic"))
	selected := model.switchSession(model.sess)()

	_, request := model.handleSendMessage("hello")
	_, _ = model.Update(selected)
	require.Len(t, model.transitions, 1, "the selection waits for the turn")
	batch, ok := request().(tea.BatchMsg)
	require.True(t, ok)
	for _, command := range batch {
		if response, ok := command().(aiResponseMsg); ok {
			_, _ = model.Update(response)
		}
	}

	assert.Empty(t, model.transitions)
	require.Len(t, model.messages, 10)
	assert.Equal(t, "message 1", model.messages[0].Content)
	assert.Equal(t, "hello", model.messages[8].Content)
	assert.Equal(t, roleAssistant, model.messages[9].Role)
	require.Len(t, *calls, 1)

	ctx := context.Background()
	other, err := model.manager.CreateSession(ctx, session.CreateSessionParams{Name: "other", Model: "m", Provider: "anthropic"})
	require.NoError(t, err)
	require.NoError(t, model.manager.AddMessage(ctx, other.ID, roleUser, "other question"))
	_, _ = model.Update(model.switchSession(other)())
	require.Len(t, model.messages, 1)
	assert.Equal(t, "other question", model.messages[0].Content)
}

// TestSwitchSession_CurrentSessionNoticeOnce verifies selecting the current session again does not
// repeat the notice about its unavailable provider.
func TestSwitchSession_CurrentSessionNoticeOnce(t *testing.T) {
	model, _ := newCompactChatModel(t, newProviderTestConfig(testSwitchProvider))
	model.clientFactory = func(*schema.AtmosConfiguration) (airegistry.Client, error) { return nil, assert.AnError }
	require.Len(t, model.messages, 9, "the history and a notice")

	_, _ = model.Update(model.switchSession(model.sess)())

	assert.Len(t, model.messages, 9)
	assert.Equal(t, testSwitchProvider, model.getCurrentProvider())
}

// TestNewChatModel_ClientFactoryCreatesSwitchedClients verifies the chat creates the client of
// another provider with the factory it was started with.
func TestNewChatModel_ClientFactoryCreatesSwitchedClients(t *testing.T) {
	isolateChatHome(t)
	model, err := NewChatModel(ChatModelParams{
		Client:        &mockAIClient{model: "m", maxTokens: 4096},
		AtmosConfig:   newProviderTestConfig("anthropic"),
		ClientFactory: fakeClientFactory,
	})
	require.NoError(t, err)

	_, _ = model.Update(model.switchProviderAsync(testSwitchProvider)())

	assert.Equal(t, testSwitchProvider, model.getCurrentProvider())
	assert.Equal(t, testSwitchProviderModel, model.client.GetModel())
}

// TestProviderSwitch_NoticeMentionsSummary verifies the notice of a provider switch says that the
// new provider can get a summary of the earlier messages only when auto-compact applies.
func TestProviderSwitch_NoticeMentionsSummary(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto-compact %t", enabled), func(t *testing.T) {
			atmosConfig := newProviderTestConfig("anthropic")
			atmosConfig.AI.Sessions.AutoCompact.Enabled = enabled
			model, _ := newCompactChatModel(t, atmosConfig)
			model.clientFactory = fakeClientFactory

			_, _ = model.Update(model.switchProviderAsync(testSwitchProvider)())

			notice := model.messages[len(model.messages)-1].Content
			assert.Contains(t, notice, "Starting fresh conversation")
			assert.Equal(t, enabled, strings.Contains(notice, "summary of the earlier messages"))
		})
	}
}

// reopenChat resumes the session of model in a new chat whose client sends to provider.
func reopenChat(t *testing.T, model *ChatModel, provider string) *ChatModel {
	t.Helper()
	sess, err := model.manager.GetSession(context.Background(), model.sess.ID)
	require.NoError(t, err)
	reopened, err := NewChatModel(ChatModelParams{
		Client:      &mockAIClient{model: "test-model", maxTokens: 4096},
		AtmosConfig: newProviderTestConfig(provider),
		Manager:     model.manager,
		Session:     sess,
	})
	require.NoError(t, err)
	return reopened
}

// addSavedTurn adds a question and an answer to the chat and waits until both are stored.
func addSavedTurn(model *ChatModel, question, answer string) {
	model.addMessage(roleUser, question)
	waitForSaves(context.Background(), model.messages)
	model.addMessage(roleAssistant, answer)
	waitForSaves(context.Background(), model.messages)
}

// sentContents returns the texts of the stored conversation that the chat sends to its provider.
func sentContents(model *ChatModel) []string {
	contents := []string{}
	for _, msg := range model.buildFilteredMessages() {
		contents = append(contents, msg.Content)
	}
	return contents
}

// TestResumedSession_MessagesKeepTheirProvider verifies a resumed session sends each provider only
// the messages exchanged with it: the turns of a fallback provider do not go to the session's own
// provider when that is available again, and the session's other messages do not go to the fallback.
func TestResumedSession_MessagesKeepTheirProvider(t *testing.T) {
	own := []string{"message 1", "message 2", "message 3", "message 4", "message 5", "message 6", "message 7", "message 8"}
	fallback := []string{"fallback question", "fallback answer"}
	tests := []struct {
		name            string
		sessionProvider string // The provider the session has when it is resumed.
		provider        string // The provider of the chat that resumes it.
		want            []string
	}{
		{"own provider is available again", "anthropic", "anthropic", own},
		{"fallback provider again", "anthropic", testSwitchProvider, fallback},
		{"after a switch to the other provider", testSwitchProvider, testSwitchProvider, fallback},
		{"after a switch, with the first provider", testSwitchProvider, "anthropic", own},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, _, storage := newStoredChatModel(t, newProviderTestConfig(testSwitchProvider))
			require.True(t, model.usesFallbackProvider())
			addSavedTurn(model, fallback[0], fallback[1])
			ctx := context.Background()
			sess, err := storage.GetSession(ctx, model.sess.ID)
			require.NoError(t, err)
			sess.Provider = tt.sessionProvider
			require.NoError(t, storage.UpdateSession(ctx, sess))

			reopened := reopenChat(t, model, tt.provider)
			assert.Equal(t, tt.want, sentContents(reopened))
			assert.Equal(t, "fallback answer", reopened.messages[9].Content, "the whole transcript is shown")

			// Selecting the session in the session list restores its messages the same way.
			stored, err := reopened.manager.GetMessages(ctx, sess.ID, 0)
			require.NoError(t, err)
			reopened.sess = nil
			_ = reopened.handleSessionSwitched(&sessionSwitchedMsg{session: sess, messages: stored, current: tt.provider, client: reopened.client})
			if tt.provider != tt.sessionProvider {
				return // The session list switches to the session's provider.
			}
			assert.Equal(t, tt.want, sentContents(reopened))
		})
	}
}

// TestConvertSessionMessages_WithoutProvider verifies a message that an earlier version stored
// without a provider gets the session's, and a system message none.
func TestConvertSessionMessages_WithoutProvider(t *testing.T) {
	model := &ChatModel{}
	model.convertSessionMessages([]*session.Message{
		{ID: 1, Role: roleUser, Content: "old"},
		{ID: 2, Role: roleAssistant, Content: "new", Provider: "openai"},
		{ID: 3, Role: roleSystem, Content: "notice"},
	}, "anthropic")

	require.Len(t, model.messages, 3)
	assert.Equal(t, "anthropic", model.messages[0].Provider)
	assert.Equal(t, "openai", model.messages[1].Provider)
	assert.Empty(t, model.messages[2].Provider)
}

// TestChatModel_AutoCompactKeepsMessagesOfReplacedSession verifies the chat sends its whole
// conversation when another process deleted the session: no summary replaces those messages.
func TestChatModel_AutoCompactKeepsMessagesOfReplacedSession(t *testing.T) {
	archived := newCompactedHistory([]*session.Message{{ID: 1}, {ID: -1, IsSummary: true, Summarizes: []int64{2, 3}}, {ID: 4}}).archived
	assert.Equal(t, map[int64]bool{2: true, 3: true}, archived)

	model, calls, storage := newStoredChatModel(t, compactConfig(true))
	require.NoError(t, storage.DeleteSession(context.Background(), model.sess.ID))

	_ = model.getAIResponseWithContext("hello", context.Background())()

	contents := requestContents(t, calls)
	require.Len(t, contents, 9)
	assert.Equal(t, "message 1", contents[0])
	assert.Equal(t, "hello", contents[8])
}

// TestAddMessage_StoredWithChatTime verifies a message is stored with the time it was added to the
// chat, so the storage order is the chat's order also when saves overlap.
func TestAddMessage_StoredWithChatTime(t *testing.T) {
	model, _ := newCompactChatModel(t, compactConfig(false))
	// A last message later than the clock stands for a clock that did not move between two messages
	// (it is coarse on Windows) or was set back.
	last := time.Now().Add(time.Hour).Round(0)
	model.messages[7].Time = last
	model.addMessage(roleAssistant, "answer")
	model.addMessage(roleUser, "question")
	assert.True(t, model.messages[8].Time.After(last))
	assert.True(t, model.messages[9].Time.After(model.messages[8].Time))
	waitForSaves(context.Background(), model.messages)

	stored, err := model.manager.GetMessages(context.Background(), model.sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, stored, 10)
	for i, want := range model.messages[8:] {
		assert.Equal(t, want.Content, stored[8+i].Content)
		assert.True(t, want.Time.Equal(stored[8+i].CreatedAt))
	}
}
