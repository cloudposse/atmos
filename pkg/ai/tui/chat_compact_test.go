package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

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
	assert.Equal(t, types.RoleAssistant, messages[0].Role)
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
