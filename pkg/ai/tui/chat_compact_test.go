package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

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
	require.Len(t, model.messages, 8, "the session history is loaded")

	calls := &[]systemPromptCall{}
	model.client = newRecordingClient(t, calls)
	return model, calls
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
	summaries, archived := model.runAutoCompact(context.Background())

	assert.Nil(t, summaries)
	assert.Empty(t, archived)
}

// TestChatModel_AutoCompactStorageFailureSkipsCompaction verifies a session storage failure
// skips auto-compact for the turn: no summaries and no replaced messages, so the full in-memory
// history is sent.
func TestChatModel_AutoCompactStorageFailureSkipsCompaction(t *testing.T) {
	model, _ := newCompactChatModel(t, compactConfig(true))
	require.NoError(t, model.manager.Close())

	summaries, archived := model.runAutoCompact(context.Background())
	assert.Nil(t, summaries)
	assert.Empty(t, archived)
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
	require.Len(t, contents, 7, "summary + unsaved + 4 recent + new message")
	assert.Contains(t, contents[0], "SUMMARY OF EARLIER CONVERSATION")
	assert.Equal(t, []string{"unsaved question", "message 5", "message 6", "message 7", "message 8", "hello"}, contents[1:])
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
	require.NotEmpty(t, contents)
	assert.Contains(t, contents[0], "SUMMARY OF EARLIER CONVERSATION")
	assert.Equal(t, []string{"message 1", "unsaved question", "message 5", "message 6", "message 7", "message 8", "hello"}, contents[1:],
		"the unsaved message keeps its place; only the stored one is replaced")
}

// TestChatModel_AddMessageRecordsStorageID verifies a message added in the chat gets the ID
// it is stored under, so a later compaction can replace it.
func TestChatModel_AddMessageRecordsStorageID(t *testing.T) {
	model, _ := newCompactChatModel(t, compactConfig(true))

	model.addMessage(roleUser, "added in chat")
	added := model.messages[len(model.messages)-1]
	require.NotNil(t, added.storedID)
	require.Eventually(t, func() bool { return added.storedID.Load() != 0 }, 5*time.Second, 5*time.Millisecond)

	stored, err := model.manager.GetMessages(context.Background(), model.sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, stored, 9)
	byID := map[int64]string{}
	for _, msg := range stored {
		byID[msg.ID] = msg.Content
	}
	assert.Equal(t, "added in chat", byID[added.storedID.Load()])

	// A message that is never stored has no ID.
	model.addMessage(roleSystem, "status")
	assert.Nil(t, model.messages[len(model.messages)-1].storedID)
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
