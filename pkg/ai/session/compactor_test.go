package session

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/schema"
)

// MockStorage implements Storage interface for testing.
type MockStorage struct {
	summaries        []*Summary
	archivedMessages []int64
	activeMessages   []*Message
}

func (m *MockStorage) StoreSummary(ctx context.Context, summary *Summary) error {
	m.summaries = append(m.summaries, summary)
	return nil
}

func (m *MockStorage) GetSummaries(ctx context.Context, sessionID string) ([]*Summary, error) {
	return m.summaries, nil
}

func (m *MockStorage) ArchiveMessages(ctx context.Context, messageIDs []int64) error {
	m.archivedMessages = append(m.archivedMessages, messageIDs...)
	return nil
}

func (m *MockStorage) GetActiveMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	return m.activeMessages, nil
}

// Implement remaining Storage interface methods as no-ops for testing.
func (m *MockStorage) CreateSession(ctx context.Context, session *Session) error { return nil }

func (m *MockStorage) GetSession(ctx context.Context, id string) (*Session, error) {
	return nil, nil
}

func (m *MockStorage) GetSessionByName(ctx context.Context, projectPath, name string) (*Session, error) {
	return nil, nil
}

func (m *MockStorage) ListSessions(ctx context.Context, projectPath string, limit int) ([]*Session, error) {
	return nil, nil
}
func (m *MockStorage) UpdateSession(ctx context.Context, session *Session) error { return nil }
func (m *MockStorage) DeleteSession(ctx context.Context, id string) error        { return nil }
func (m *MockStorage) DeleteOldSessions(ctx context.Context, olderThan time.Time) (int, error) {
	return 0, nil
}
func (m *MockStorage) AddMessage(ctx context.Context, message *Message) error { return nil }
func (m *MockStorage) GetMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	return nil, nil
}

func (m *MockStorage) GetMessageCount(ctx context.Context, sessionID string) (int, error) {
	return 0, nil
}
func (m *MockStorage) AddContext(ctx context.Context, item *ContextItem) error { return nil }
func (m *MockStorage) GetContext(ctx context.Context, sessionID string) ([]*ContextItem, error) {
	return nil, nil
}
func (m *MockStorage) DeleteContext(ctx context.Context, sessionID string) error { return nil }
func (m *MockStorage) Close() error                                              { return nil }
func (m *MockStorage) Migrate() error                                            { return nil }

// generateTestMessages creates test messages for compaction testing.
func generateTestMessages(count int) []*Message {
	messages := make([]*Message, count)
	baseTime := time.Now().Add(-time.Hour * time.Duration(count))

	for i := 0; i < count; i++ {
		role := RoleUser
		if i%2 == 1 {
			role = RoleAssistant
		}

		messages[i] = &Message{
			ID:        int64(i + 1),
			SessionID: "test-session",
			Role:      role,
			Content:   "Test message " + string(rune(i+1)),
			CreatedAt: baseTime.Add(time.Minute * time.Duration(i)),
			Archived:  false,
		}
	}

	return messages
}

func TestCompactor_ShouldCompact(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	tests := []struct {
		name               string
		messageCount       int
		maxMessages        int
		threshold          float64
		compactRatio       float64
		preserveRecent     int
		expectCompact      bool
		expectNumToCompact int
	}{
		{
			name:           "below threshold - no compaction",
			messageCount:   30,
			maxMessages:    50,
			threshold:      0.75,
			compactRatio:   0.4,
			preserveRecent: 10,
			expectCompact:  false,
		},
		{
			name:               "at threshold - trigger compaction",
			messageCount:       38,
			maxMessages:        50,
			threshold:          0.75,
			compactRatio:       0.4,
			preserveRecent:     10,
			expectCompact:      true,
			expectNumToCompact: 15, // 38 * 0.4 = 15.2, rounded down
		},
		{
			name:               "above threshold - trigger compaction",
			messageCount:       45,
			maxMessages:        50,
			threshold:          0.75,
			compactRatio:       0.4,
			preserveRecent:     10,
			expectCompact:      true,
			expectNumToCompact: 18, // 45 * 0.4 = 18
		},
		{
			name:               "preserve recent limits compaction",
			messageCount:       25,
			maxMessages:        30,
			threshold:          0.75,
			compactRatio:       0.8, // Want to compact 20 messages (80%)
			preserveRecent:     20,  // But must preserve 20
			expectCompact:      true,
			expectNumToCompact: 5, // Can only compact 5 (25 - 20 = 5)
		},
		{
			name:           "disabled - no compaction",
			messageCount:   45,
			maxMessages:    50,
			threshold:      0.75,
			compactRatio:   0.4,
			preserveRecent: 10,
			expectCompact:  false, // Explicitly disabled below
		},
		{
			name:           "unlimited messages - no compaction",
			messageCount:   100,
			maxMessages:    0, // Unlimited
			threshold:      0.75,
			compactRatio:   0.4,
			preserveRecent: 10,
			expectCompact:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			messages := generateTestMessages(tt.messageCount)
			config := &CompactConfig{
				Enabled:          tt.name != "disabled - no compaction",
				TriggerThreshold: tt.threshold,
				CompactRatio:     tt.compactRatio,
				PreserveRecent:   tt.preserveRecent,
			}

			shouldCompact, plan := compactor.ShouldCompact(messages, tt.maxMessages, config)

			assert.Equal(t, tt.expectCompact, shouldCompact, "ShouldCompact mismatch")

			if tt.expectCompact {
				require.NotNil(t, plan, "Plan should not be nil when compaction is needed")
				assert.Equal(t, tt.messageCount, plan.TotalMessages, "Total messages mismatch")
				assert.Equal(t, tt.expectNumToCompact, len(plan.MessagesToCompact), "Messages to compact count mismatch")
				assert.Equal(t, tt.messageCount-tt.expectNumToCompact, len(plan.MessagesToKeep), "Messages to keep count mismatch")
				assert.NotEmpty(t, plan.Reason, "Reason should be provided")
			} else if plan != nil {
				assert.Nil(t, plan, "Plan should be nil when no compaction needed")
			}
		})
	}
}

func TestCompactor_Compact_SimpleSummary(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	messages := generateTestMessages(20)
	plan := &CompactPlan{
		SessionID:         "test-session",
		TotalMessages:     20,
		MessagesToCompact: messages[:10],
		MessagesToKeep:    messages[10:],
		Reason:            "Test compaction",
	}

	config := &CompactConfig{
		Enabled:      true,
		UseAISummary: false, // Force simple summary
	}

	result, err := compactor.Compact(context.Background(), plan, config)

	require.NoError(t, err, "Compact should not error")
	require.NotNil(t, result, "Result should not be nil")

	// Verify result.
	assert.True(t, result.Success, "Compaction should succeed")
	assert.NotEmpty(t, result.SummaryID, "Summary ID should be generated")
	assert.NotEmpty(t, result.SummaryContent, "Summary content should not be empty")
	assert.Equal(t, 10, len(result.OriginalMessageIDs), "Should have 10 archived message IDs")

	// Verify storage was called.
	assert.Len(t, storage.summaries, 1, "Should store one summary")
	assert.Len(t, storage.archivedMessages, 10, "Should archive 10 messages")

	// Verify summary content format.
	assert.Contains(t, result.SummaryContent, "SUMMARY OF EARLIER CONVERSATION", "Summary should have header")
	assert.Contains(t, result.SummaryContent, "Summarized 10 messages", "Summary should include count")
}

func TestCompactor_GenerateSimpleSummary(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil).(*DefaultCompactor)

	messages := []*Message{
		{
			ID:      1,
			Role:    RoleUser,
			Content: "What is the VPC CIDR?",
		},
		{
			ID:      2,
			Role:    RoleAssistant,
			Content: "The VPC CIDR is 10.0.0.0/16 for production",
		},
		{
			ID:      3,
			Role:    RoleUser,
			Content: strings.Repeat("Very long message content ", 20), // Long message to test truncation
		},
	}

	summary := compactor.generateSimpleSummary(messages)

	// Verify summary structure.
	assert.Contains(t, summary, "SUMMARY OF EARLIER CONVERSATION", "Should have header")
	assert.Contains(t, summary, "[user]:", "Should include user role")
	assert.Contains(t, summary, "[assistant]:", "Should include assistant role")
	assert.Contains(t, summary, "Summarized 3 messages", "Should include message count")

	// Verify truncation of long messages.
	assert.Contains(t, summary, "...", "Long messages should be truncated")

	// Verify actual content is included.
	assert.Contains(t, summary, "VPC CIDR", "Should include actual message content")
}

func TestCompactor_BuildSummarizationPrompt(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil).(*DefaultCompactor)

	messages := []*Message{
		{
			ID:      1,
			Role:    RoleUser,
			Content: "Configure VPC for production",
		},
		{
			ID:      2,
			Role:    RoleAssistant,
			Content: "I'll help configure the VPC. What CIDR should we use?",
		},
		{
			ID:      3,
			Role:    RoleUser,
			Content: "Use 10.0.0.0/16 for growth capacity",
		},
	}

	prompt := compactor.buildSummarizationPrompt(messages)

	// Verify prompt structure.
	assert.Contains(t, prompt, "infrastructure management with Atmos", "Should mention Atmos")
	assert.Contains(t, prompt, "Infrastructure decisions", "Should emphasize infrastructure decisions")
	assert.Contains(t, prompt, "VPC", "Should mention VPC in context")
	assert.Contains(t, prompt, "Security decisions", "Should mention security")
	assert.Contains(t, prompt, "CONVERSATION TO SUMMARIZE:", "Should have conversation section")

	// Verify message content is included.
	assert.Contains(t, prompt, "Configure VPC for production", "Should include message 1")
	assert.Contains(t, prompt, "10.0.0.0/16", "Should include message 3")

	// Verify formatting.
	assert.Contains(t, prompt, "[Message 1] User:", "Should format user messages")
	assert.Contains(t, prompt, "[Message 2] Assistant:", "Should format assistant messages")

	// Verify instructions.
	assert.Contains(t, prompt, "DO NOT include:", "Should have exclusion instructions")
	assert.Contains(t, prompt, "150-400 words", "Should specify summary length")
}

func TestCompactor_DefaultCompactConfig(t *testing.T) {
	cfg := DefaultCompactConfig()
	config := &cfg

	// Verify defaults.
	assert.False(t, config.Enabled, "Should be disabled by default")
	assert.Equal(t, 0.75, config.TriggerThreshold, "Default threshold should be 0.75")
	assert.Equal(t, 0.4, config.CompactRatio, "Default ratio should be 0.4")
	assert.Equal(t, 10, config.PreserveRecent, "Default preserve should be 10")
	assert.False(t, config.UseAISummary, "Should not send messages to a provider by default")
	assert.False(t, config.ShowSummaryMarkers, "Should not show markers by default")
}

func TestCompactor_Compact_WithNilPlan(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	config := &CompactConfig{
		Enabled: true,
	}

	result, err := compactor.Compact(context.Background(), nil, config)

	assert.Error(t, err, "Should error with nil plan")
	assert.Nil(t, result, "Result should be nil")
	assert.Contains(t, err.Error(), "plan is nil", "Error should mention nil plan")
}

func TestCompactor_MessageSelection(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	// Create 50 messages.
	messages := generateTestMessages(50)

	config := &CompactConfig{
		Enabled:          true,
		TriggerThreshold: 0.75, // Trigger at 38
		CompactRatio:     0.4,  // Compact 20 messages (40% of 50)
		PreserveRecent:   10,   // Keep last 10
	}

	shouldCompact, plan := compactor.ShouldCompact(messages, 50, config)

	require.True(t, shouldCompact, "Should trigger compaction")
	require.NotNil(t, plan, "Plan should not be nil")

	// Verify message selection.
	assert.Equal(t, 20, len(plan.MessagesToCompact), "Should select 20 messages to compact")
	assert.Equal(t, 30, len(plan.MessagesToKeep), "Should keep 30 messages")

	// Verify oldest messages are selected.
	assert.Equal(t, int64(1), plan.MessagesToCompact[0].ID, "First message should be ID 1")
	assert.Equal(t, int64(20), plan.MessagesToCompact[len(plan.MessagesToCompact)-1].ID, "Last compacted should be ID 20")

	// Verify kept messages are the newer ones.
	assert.Equal(t, int64(21), plan.MessagesToKeep[0].ID, "First kept message should be ID 21")
	assert.Equal(t, int64(50), plan.MessagesToKeep[len(plan.MessagesToKeep)-1].ID, "Last kept message should be ID 50")
}

func TestCompactor_SummaryStorage(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	messages := generateTestMessages(10)
	plan := &CompactPlan{
		SessionID:         "test-session-123",
		TotalMessages:     10,
		MessagesToCompact: messages,
		MessagesToKeep:    []*Message{},
		Reason:            "Test storage",
	}

	config := &CompactConfig{
		Enabled:      true,
		UseAISummary: false,
	}

	result, err := compactor.Compact(context.Background(), plan, config)

	require.NoError(t, err, "Compact should succeed")
	require.NotNil(t, result, "Result should not be nil")

	// Verify summary was stored.
	require.Len(t, storage.summaries, 1, "Should store exactly one summary")

	summary := storage.summaries[0]
	assert.Equal(t, "test-session-123", summary.SessionID, "Session ID should match")
	assert.Equal(t, result.SummaryID, summary.ID, "Summary ID should match result")
	assert.NotEmpty(t, summary.SummaryContent, "Summary content should not be empty")
	assert.Equal(t, "Messages 1-10", summary.MessageRange, "Message range should be formatted correctly")
	assert.Len(t, summary.OriginalMessageIDs, 10, "Should have 10 original message IDs")

	// Verify messages were archived.
	assert.Len(t, storage.archivedMessages, 10, "Should archive 10 messages")
	for i := 0; i < 10; i++ {
		assert.Contains(t, storage.archivedMessages, int64(i+1), "Message %d should be archived", i+1)
	}
}

func TestCompactor_AIFallback(t *testing.T) {
	storage := &MockStorage{}

	// Create compactor with nil config to force AI failure.
	compactor := NewCompactor(storage, nil)

	messages := generateTestMessages(5)
	plan := &CompactPlan{
		SessionID:         "test-session",
		TotalMessages:     5,
		MessagesToCompact: messages,
		MessagesToKeep:    []*Message{},
		Reason:            "Test AI fallback",
	}

	config := &CompactConfig{
		Enabled:      true,
		UseAISummary: true, // Try AI but should fail
	}

	// Should succeed with fallback to simple summary.
	result, err := compactor.Compact(context.Background(), plan, config)

	require.NoError(t, err, "Should not error even when AI fails")
	require.NotNil(t, result, "Result should not be nil")
	assert.True(t, result.Success, "Should succeed with fallback")
	assert.Contains(t, result.SummaryContent, "SUMMARY OF EARLIER CONVERSATION", "Should use simple summary")
}

func TestCompactor_EmptyMessages(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	var messages []*Message

	config := &CompactConfig{
		Enabled:          true,
		TriggerThreshold: 0.75,
		CompactRatio:     0.4,
		PreserveRecent:   10,
	}

	shouldCompact, plan := compactor.ShouldCompact(messages, 50, config)

	assert.False(t, shouldCompact, "Should not compact empty messages")
	assert.Nil(t, plan, "Plan should be nil for empty messages")
}

func TestCompactor_TokenEstimation(t *testing.T) {
	storage := &MockStorage{}
	compactor := NewCompactor(storage, nil)

	messages := []*Message{
		{
			ID:      1,
			Role:    RoleUser,
			Content: strings.Repeat("test ", 100), // ~500 chars = ~125 tokens
		},
		{
			ID:      2,
			Role:    RoleAssistant,
			Content: strings.Repeat("response ", 100), // ~900 chars = ~225 tokens
		},
	}

	plan := &CompactPlan{
		SessionID:         "test-session",
		TotalMessages:     2,
		MessagesToCompact: messages,
		MessagesToKeep:    []*Message{},
	}

	config := &CompactConfig{
		Enabled:      true,
		UseAISummary: false,
	}

	result, err := compactor.Compact(context.Background(), plan, config)

	require.NoError(t, err, "Compact should succeed")
	require.NotNil(t, result, "Result should not be nil")

	// Token count should be estimated (rough: chars / 4).
	assert.Greater(t, result.TokenCount, 0, "Token count should be estimated")
}

// TestCompactor_AISummaryClientHasNoMCPServers verifies the client that writes an AI summary gets no
// MCP servers, because their tools would run without the chat's approval, and that the shared
// configuration keeps them.
func TestCompactor_AISummaryClientHasNoMCPServers(t *testing.T) {
	const provider = "summary-test-provider"
	client := airegistry.NewMockClient(gomock.NewController(t))
	client.EXPECT().SendMessage(gomock.Any(), gomock.Any()).Return("AI summary", nil)
	var servers []map[string]schema.MCPServerConfig
	airegistry.Register(provider, func(_ context.Context, atmosConfig *schema.AtmosConfiguration) (airegistry.Client, error) {
		servers = append(servers, atmosConfig.MCP.Servers)
		return client, nil
	})

	atmosConfig := &schema.AtmosConfiguration{
		AI:  schema.AISettings{Enabled: true, DefaultProvider: provider},
		MCP: schema.MCPSettings{Servers: map[string]schema.MCPServerConfig{"aws": {Command: "aws-mcp"}}},
	}
	plan := &CompactPlan{SessionID: "s", MessagesToCompact: generateTestMessages(2)}

	result, err := NewCompactor(&MockStorage{}, atmosConfig).Compact(context.Background(), plan, &CompactConfig{Enabled: true, UseAISummary: true})

	require.NoError(t, err)
	assert.Contains(t, result.SummaryContent, "AI summary")
	require.Len(t, servers, 1)
	assert.Empty(t, servers[0])
	assert.Contains(t, atmosConfig.MCP.Servers, "aws")
}

// TestGetMessagesWithCompaction_ReloadFailureAfterCompaction verifies a failed reload after a
// successful compaction is returned as an error. Returning the reloaded active messages with
// the previous summaries would drop the compacted conversation without any sign of it, since
// the compacted messages are archived and only their new summary carries them.
func TestGetMessagesWithCompaction_ReloadFailureAfterCompaction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		table string
		want  string
	}{
		{name: "summaries", table: "message_summaries", want: "reload summaries after compaction"},
		{name: "active messages", table: "messages", want: "reload active messages after compaction"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			manager := newContextTestManager(t, t.TempDir(), &schema.AtmosConfiguration{})
			ctx := context.Background()
			sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "reload", Model: "m", Provider: "anthropic"})
			require.NoError(t, err)
			require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleUser, "question"))

			// The compaction succeeds, then its table becomes unreadable for the reload.
			mockCompactor := NewMockCompactor(gomock.NewController(t))
			mockCompactor.EXPECT().ShouldCompact(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(true, &CompactPlan{MessagesToCompact: []*Message{{ID: 1}}})
			mockCompactor.EXPECT().Compact(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, *CompactPlan, *CompactConfig) (*CompactResult, error) {
					_, err := sqliteDB(t, manager).Exec("DROP TABLE " + tt.table)
					require.NoError(t, err)
					return &CompactResult{Success: true}, nil
				})
			manager.compactor = mockCompactor

			messages, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Nil(t, messages)
		})
	}
}

// TestGetMessagesWithCompaction_FailedArchiveNeverDuplicatesConversation verifies a compaction
// that fails to archive messages stores no summary of them, and that summaries left behind by
// earlier versions in that case never send the conversation twice: they are ignored while their
// messages are still active, and once a later compaction succeeds, only its summary of those
// messages is used. Disjoint summaries are all kept.
func TestGetMessagesWithCompaction_FailedArchiveNeverDuplicatesConversation(t *testing.T) {
	t.Parallel()

	atmosConfig := &schema.AtmosConfiguration{AI: schema.AISettings{
		MaxHistoryMessages: 10,
		Sessions: schema.AISessionSettings{
			Enabled: true,
			AutoCompact: schema.AIAutoCompactConfig{
				Enabled:          true,
				TriggerThreshold: 0.5,
				CompactRatio:     0.5,
				PreserveRecent:   2,
				UseAISummary:     false, // Never call a provider to summarize.
			},
		},
	}}
	manager := newContextTestManager(t, t.TempDir(), atmosConfig)
	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "archive", Model: "m", Provider: "anthropic"})
	require.NoError(t, err)
	addMessages := func(from, to int) {
		for i := from; i <= to; i++ {
			require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleUser, fmt.Sprintf("message %d", i)))
		}
	}
	split := func(messages []*Message) (summaries, contents []string) {
		for _, msg := range messages {
			if msg.IsSummary {
				summaries = append(summaries, msg.Content)
			} else {
				contents = append(contents, msg.Content)
			}
		}
		return summaries, contents
	}
	addMessages(1, 8)

	// The archive write of each compaction fails.
	db := sqliteDB(t, manager)
	_, err = db.Exec(`CREATE TRIGGER fail_archive BEFORE UPDATE OF archived ON messages
		BEGIN SELECT RAISE(FAIL, 'archive failed'); END`)
	require.NoError(t, err)
	for range 2 {
		messages, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
		require.NoError(t, err)
		summaries, contents := split(messages)
		assert.Empty(t, summaries, "a summary whose messages are still active is not used")
		require.Len(t, contents, 8)
		assert.Equal(t, "message 1", contents[0])
		assert.Equal(t, "message 8", contents[7])
	}
	stored, err := manager.storage.GetSummaries(ctx, sess.ID)
	require.NoError(t, err)
	require.Empty(t, stored, "a failed compaction leaves no summary behind")

	// Earlier versions did leave one per failed compaction.
	active, err := manager.storage.GetActiveMessages(ctx, sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, active, 8)
	for i := range 2 {
		require.NoError(t, manager.storage.StoreSummary(ctx, testSummary(sess.ID, fmt.Sprintf("leftover-%d", i), active[:4])))
	}
	leftover, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
	require.NoError(t, err)
	summaries, contents := split(leftover)
	assert.Empty(t, summaries, "a summary whose messages are still active is not used")
	assert.Len(t, contents, 8)

	// A later compaction of the same messages succeeds: only its summary is used.
	_, err = db.Exec("DROP TRIGGER fail_archive")
	require.NoError(t, err)
	messages, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
	require.NoError(t, err)
	summaries, contents = split(messages)
	assert.NotContains(t, strings.Join(summaries, "\n"), "leftover")
	require.Len(t, summaries, 1, "older summaries of the same messages are not used")
	assert.Equal(t, []string{"message 5", "message 6", "message 7", "message 8"}, contents)

	// A compaction of other messages adds a second summary that is used too.
	addMessages(9, 12)
	messages, err = manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
	require.NoError(t, err)
	summaries, contents = split(messages)
	assert.Len(t, summaries, 2, "summaries of different messages are all used")
	assert.Equal(t, []string{"message 9", "message 10", "message 11", "message 12"}, contents)
}

// testSummary returns a summary of messages whose text is its ID.
func testSummary(sessionID, id string, messages []*Message) *Summary {
	summary := &Summary{ID: id, SessionID: sessionID, Provider: "anthropic", SummaryContent: id, CompactedAt: time.Now()}
	for _, msg := range messages {
		summary.OriginalMessageIDs = append(summary.OriginalMessageIDs, msg.ID)
	}
	return summary
}

// newCommitTestSession returns a manager and the messages of a session with six of them.
func newCommitTestSession(t *testing.T) (*Manager, *SQLiteStorage, []*Message) {
	t.Helper()
	manager := newContextTestManager(t, t.TempDir(), &schema.AtmosConfiguration{})
	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "commit", Model: "m", Provider: "anthropic"})
	require.NoError(t, err)
	for i := 1; i <= 6; i++ {
		message := &Message{SessionID: sess.ID, Role: RoleUser, Content: fmt.Sprintf("message %d", i)}
		require.NoError(t, manager.SaveMessage(ctx, message))
		require.Positive(t, message.ID)
	}
	storage, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok)
	active, err := storage.GetActiveMessages(ctx, sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, active, 6)
	return manager, storage, active
}

// createOldDatabase creates a session database as versions without the provider of messages did. Its
// sessions "one" and "two" use other providers, and have a question each; "one" has a system message too.
func createOldDatabase(t *testing.T) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sessions.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, statement := range schemaMigrations() {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	for _, statement := range []string{
		`ALTER TABLE messages DROP COLUMN provider`,
		`INSERT INTO sessions (id, name, project_path, model, provider, created_at, updated_at, metadata) VALUES
			('one', 'one', '/p', 'm', 'anthropic', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '{}'),
			('two', 'two', '/p', 'm', 'openai', '2026-01-01 00:00:00', '2026-01-01 00:00:00', '{}')`,
		`INSERT INTO messages (session_id, role, content, created_at) VALUES
			('one', 'user', 'question one', '2026-01-01 00:00:01'),
			('one', 'system', 'notice', '2026-01-01 00:00:02'),
			('two', 'user', 'question two', '2026-01-01 00:00:01')`,
	} {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	return path, db
}

// storedProviders returns the providers of a session's messages, by content.
func storedProviders(t *testing.T, storage *SQLiteStorage, sessionID string) map[string]string {
	t.Helper()
	messages, err := storage.GetMessages(context.Background(), sessionID, 0)
	require.NoError(t, err)
	active, err := storage.GetActiveMessages(context.Background(), sessionID, 0)
	require.NoError(t, err)
	require.Equal(t, messages, active, "both queries read the provider")
	providers := make(map[string]string, len(messages))
	for _, msg := range messages {
		providers[msg.Content] = msg.Provider
	}
	return providers
}

// TestMigrate_OldMessagesGetSessionProvider verifies a database of an earlier version gets the
// provider of its messages once, also when several processes open it at the same time, and that an
// earlier version can still write to it.
func TestMigrate_OldMessagesGetSessionProvider(t *testing.T) {
	t.Parallel()

	path, db := createOldDatabase(t)
	const concurrency = 5
	storages := make([]*SQLiteStorage, concurrency)
	errs := make([]error, concurrency)
	var wg sync.WaitGroup
	for i := range concurrency {
		wg.Go(func() { storages[i], errs[i] = NewSQLiteStorage(path) })
	}
	wg.Wait()
	for i := range concurrency {
		require.NoError(t, errs[i])
		t.Cleanup(func() { _ = storages[i].Close() })
	}
	storage := storages[0]
	assert.Equal(t, map[string]string{"question one": "anthropic", "notice": ""}, storedProviders(t, storage, "one"))
	assert.Equal(t, map[string]string{"question two": "openai"}, storedProviders(t, storage, "two"))

	// A later provider switch of the session does not change whose messages they are.
	ctx := context.Background()
	sess, err := storage.GetSession(ctx, "one")
	require.NoError(t, err)
	sess.Provider = "gemini"
	require.NoError(t, storage.UpdateSession(ctx, sess))
	require.NoError(t, storage.Migrate())
	assert.Equal(t, "anthropic", storedProviders(t, storage, "one")["question one"])

	_, err = db.Exec(`INSERT INTO messages (session_id, role, content, created_at) VALUES ('two', 'user', 'old version', '2026-01-01 00:00:03')`)
	require.NoError(t, err)
	sess, err = storage.GetSession(ctx, "two")
	require.NoError(t, err)
	sess.Provider = "gemini"
	require.NoError(t, storage.UpdateSession(ctx, sess))
	assert.Equal(t, map[string]string{"question two": "openai", "old version": "openai"}, storedProviders(t, storage, "two"),
		"an earlier version's message gets the provider its session had when it was added")
}

// TestCreateMessageProvider_AddedByAnotherProcess verifies losing the race to add the column is no
// error and keeps the stored providers.
func TestCreateMessageProvider_AddedByAnotherProcess(t *testing.T) {
	t.Parallel()

	path, _ := createOldDatabase(t)
	storage, err := NewSQLiteStorage(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })

	require.NoError(t, storage.createMessageProvider())
	assert.Equal(t, map[string]string{"question two": "openai"}, storedProviders(t, storage, "two"))
}

// TestCreateMessageProvider_AddsTriggerWithColumn verifies an earlier version's message gets its
// provider from the moment the column exists, also before the migration that added it has ended.
func TestCreateMessageProvider_AddsTriggerWithColumn(t *testing.T) {
	t.Parallel()

	_, db := createOldDatabase(t)
	storage := &SQLiteStorage{db: db}
	require.NoError(t, storage.createMessageProvider())

	_, err := db.Exec(`INSERT INTO messages (session_id, role, content, created_at) VALUES ('two', 'user', 'old version', '2026-01-01 00:00:03')`)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"question two": "openai", "old version": "openai"}, storedProviders(t, storage, "two"))
}

// TestMigrate_NewDatabaseHasProviderTrigger verifies a database that had the column from the start
// also gives an earlier version's message its provider.
func TestMigrate_NewDatabaseHasProviderTrigger(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	sess := createSessionWithMessages(t, manager, "new")
	_, err := sqliteDB(t, manager).Exec(`INSERT INTO messages (session_id, role, content, created_at) VALUES (?, 'user', 'old version', '2026-01-01 00:00:03')`, sess.ID)
	require.NoError(t, err)

	messages, err := manager.GetMessages(context.Background(), sess.ID, 0)
	require.NoError(t, err)
	providers := make(map[string]string, len(messages))
	for _, msg := range messages {
		providers[msg.Content] = msg.Provider
	}
	require.NotEmpty(t, sess.Provider)
	assert.Equal(t, sess.Provider, providers["old version"])
}

// TestMigrate_FailureKeepsOldDatabase verifies a failed migration is reported and changes nothing,
// so the next start repeats it.
func TestMigrate_FailureKeepsOldDatabase(t *testing.T) {
	t.Parallel()

	for name, statement := range map[string]string{
		"column cannot be added":     `PRAGMA query_only = ON`,
		"providers cannot be stored": `CREATE TRIGGER no_update BEFORE UPDATE ON messages BEGIN SELECT RAISE(ABORT, 'refused'); END`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, db := createOldDatabase(t)
			db.SetMaxOpenConns(1)
			storage := &SQLiteStorage{db: db}
			_, err := db.Exec(statement)
			require.NoError(t, err)

			require.Error(t, storage.Migrate())
			exists, err := storage.hasMessageProvider()
			require.NoError(t, err)
			assert.False(t, exists, "the column is added only with the providers")

			require.NoError(t, db.Close())
			require.Error(t, storage.addMessageProvider())
			require.Error(t, storage.createMessageProvider())
		})
	}
}

// TestSaveMessage_Provider verifies a message is stored with its own provider, or with the
// session's when it has none.
func TestSaveMessage_Provider(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	require.NoError(t, manager.SaveMessage(ctx, &Message{SessionID: sessionID, Role: RoleUser, Content: "fallback", Provider: "openai"}))
	require.NoError(t, manager.AddMessage(ctx, sessionID, RoleSystem, "notice"))

	providers := storedProviders(t, storage, sessionID)
	assert.Equal(t, "anthropic", providers["message 1"])
	assert.Equal(t, "openai", providers["fallback"])
	assert.Empty(t, providers["notice"])
}

// TestSaveMessage_KeepsCreationTime verifies messages are read in the order of their creation times,
// also when they are saved in another order.
func TestSaveMessage_KeepsCreationTime(t *testing.T) {
	t.Parallel()

	manager, _, messages := newCommitTestSession(t)
	ctx := context.Background()
	answered := time.Now()
	question := &Message{SessionID: messages[0].SessionID, Role: RoleUser, Content: "question", CreatedAt: answered.Add(time.Second)}
	answer := &Message{SessionID: messages[0].SessionID, Role: RoleAssistant, Content: "earlier answer", CreatedAt: answered}
	require.NoError(t, manager.SaveMessage(ctx, question))
	require.NoError(t, manager.SaveMessage(ctx, answer))

	stored, err := manager.GetMessages(ctx, question.SessionID, 0)
	require.NoError(t, err)
	require.Len(t, stored, 8)
	assert.Equal(t, "earlier answer", stored[6].Content)
	assert.Equal(t, "question", stored[7].Content)
}

// TestCommitCompaction_RejectsOverlap verifies a compaction planned from an outdated view of the
// conversation is rejected as a whole: neither its summary nor its archive is kept, so no message
// is covered by two summaries and none is lost.
func TestCommitCompaction_RejectsOverlap(t *testing.T) {
	t.Parallel()

	_, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID

	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "first", messages[:3])))
	err := storage.CommitCompaction(ctx, testSummary(sessionID, "second", messages[1:5]))
	require.ErrorIs(t, err, errUtils.ErrAICompactConflict)

	summaries, err := storage.GetSummaries(ctx, sessionID)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "first", summaries[0].SummaryContent)
	active, err := storage.GetActiveMessages(ctx, sessionID, 0)
	require.NoError(t, err)
	require.Len(t, active, 3, "messages only in the rejected compaction stay active")
	assert.Equal(t, "message 4", active[0].Content)
	assert.Equal(t, "message 6", active[2].Content)

	// A compaction of the messages that are still active is accepted.
	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "third", messages[3:5])))
	summaries, err = storage.GetSummaries(ctx, sessionID)
	require.NoError(t, err)
	assert.Len(t, summaries, 2)
}

// TestCommitCompaction_FailureChangesNothing verifies messages stay active when their summary
// cannot be stored, and that storage errors are returned.
func TestCommitCompaction_FailureChangesNothing(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	_, err := sqliteDB(t, manager).Exec("DROP TABLE message_summaries")
	require.NoError(t, err)

	require.Error(t, storage.CommitCompaction(ctx, testSummary(sessionID, "lost", messages[:3])))
	active, err := storage.GetActiveMessages(ctx, sessionID, 0)
	require.NoError(t, err)
	require.Len(t, active, 6, "the archive is rolled back with the summary")
	assert.Equal(t, "message 1", active[0].Content)

	require.Error(t, storage.CommitCompaction(ctx, testSummary(sessionID, "empty", nil)), "the summary is still written")

	require.NoError(t, storage.Close())
	err = storage.CommitCompaction(ctx, testSummary(sessionID, "closed", messages[:3]))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to begin compaction")
}

// TestGetMessagesWithCompaction_UsesCompetingCompaction verifies that when another process
// compacts the session while this one does, the conversation is built from the compaction that
// was committed, without a duplicate or a lost message.
func TestGetMessagesWithCompaction_UsesCompetingCompaction(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	plan := &CompactPlan{SessionID: sessionID, MessagesToCompact: messages[:4]}

	compactor := NewMockCompactor(gomock.NewController(t))
	compactor.EXPECT().ShouldCompact(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, plan)
	compactor.EXPECT().Compact(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ *CompactPlan, _ *CompactConfig) (*CompactResult, error) {
			// The other process commits first, from an older view with fewer messages.
			require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "competitor", messages[:3])))
			return nil, storage.CommitCompaction(ctx, testSummary(sessionID, "ours", messages[:4]))
		})
	manager.compactor = compactor
	var stages []string
	manager.SetCompactStatusCallback(func(status CompactStatus) { stages = append(stages, status.Stage) })

	got, err := manager.GetMessagesWithCompaction(ctx, sessionID, 0)
	require.NoError(t, err)
	require.Len(t, got, 4, "the competitor's summary and the three messages it left")
	assert.Equal(t, []string{"competitor", "message 4", "message 5", "message 6"}, messageContents(got))
	assert.Equal(t, []string{"starting", "failed"}, stages)
}

// messageContents returns the texts of messages in order, without the header of summaries.
func messageContents(messages []*Message) []string {
	contents := make([]string, 0, len(messages))
	for _, msg := range messages {
		contents = append(contents, strings.TrimPrefix(msg.Content, summaryHeader))
	}
	return contents
}

// TestGetMessagesWithCompaction_SummariesComeFirst verifies the summaries of compacted messages
// come before the messages that are still active, in the order they were made: they replace the
// oldest part of the conversation although they are written after the later messages.
func TestGetMessagesWithCompaction_SummariesComeFirst(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "summary of 1-2", messages[:2])))
	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "summary of 3-4", messages[2:4])))
	require.NoError(t, manager.AddMessage(ctx, sessionID, RoleUser, "message 7"))

	got, err := manager.GetMessagesWithCompaction(ctx, sessionID, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"summary of 1-2", "summary of 3-4", "message 5", "message 6", "message 7"}, messageContents(got))
	assert.True(t, got[0].IsSummary)
	assert.False(t, got[4].IsSummary)

	// A limit keeps the most recent messages.
	got, err = manager.GetMessagesWithCompaction(ctx, sessionID, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"message 6", "message 7"}, messageContents(got))
}

// TestSummaryMessages_LabelsSummaries verifies a summary is a user message, because
// Anthropic rejects a conversation that starts with an assistant message, and that its text
// always says once that it is a summary, so it is not taken for a request of the user.
func TestSummaryMessages_LabelsSummaries(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		content string
		markers bool
		want    string
	}{
		{"Uses a VPC.", false, summaryHeader + "Uses a VPC."},
		{summaryHeader + "[user]: hi", false, summaryHeader + "[user]: hi"},
		{"Uses a VPC.", true, "[SUMMARY: Messages 1-4]\n\nUses a VPC.\n\n[END SUMMARY]"},
	} {
		got := summaryMessages(
			[]*Summary{{MessageRange: "Messages 1-4", SummaryContent: tt.content}},
			&CompactConfig{ShowSummaryMarkers: tt.markers},
		)
		require.Len(t, got, 1)
		assert.Equal(t, RoleUser, got[0].Role)
		assert.Equal(t, tt.want, got[0].Content)
		assert.True(t, got[0].IsSummary)
	}
}

// TestGetMessagesWithCompaction_OverlappingSummaries verifies every message is carried exactly
// once when earlier versions stored summaries that overlap: the newest of them is used, and the
// archived messages that then have no summary are sent as they are, at their place.
func TestGetMessagesWithCompaction_OverlappingSummaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		summaries [][2]int // Message ranges, oldest summary first.
		want      []string
	}{
		{
			"newest covers the start",
			[][2]int{{1, 2}, {3, 5}, {1, 4}},
			[]string{"summary 1-4", "message 5", "message 6"},
		},
		{
			"newest covers the end",
			[][2]int{{1, 4}, {3, 5}},
			[]string{"message 1", "message 2", "summary 3-5", "message 6"},
		},
		{
			"disjoint",
			[][2]int{{1, 2}, {3, 5}},
			[]string{"summary 1-2", "summary 3-5", "message 6"},
		},
		{
			"archived without a summary",
			nil,
			[]string{"message 1", "message 2", "message 3", "message 4", "message 5", "message 6"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			manager, storage, messages := newCommitTestSession(t)
			ctx := context.Background()
			start := time.Now()
			for i, r := range tt.summaries {
				summary := testSummary(messages[0].SessionID, fmt.Sprintf("summary %d-%d", r[0], r[1]), messages[r[0]-1:r[1]])
				summary.CompactedAt = start.Add(time.Duration(i) * time.Minute)
				require.NoError(t, storage.StoreSummary(ctx, summary))
			}
			ids := make([]int64, 0, 5)
			for _, msg := range messages[:5] {
				ids = append(ids, msg.ID)
			}
			require.NoError(t, storage.ArchiveMessages(ctx, ids))

			got, err := manager.GetMessagesWithCompaction(ctx, messages[0].SessionID, 0)
			require.NoError(t, err)
			assert.Equal(t, tt.want, messageContents(got))
		})
	}
}

// TestImportSession_CompactedSessionKeepsWholeConversation verifies a compacted session loses
// nothing through an export and an import: a checkpoint has no summaries, so every message of
// the imported session is sent as it is.
func TestImportSession_CompactedSessionKeepsWholeConversation(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "summary", messages[:4])))

	checkpoint := filepath.Join(t.TempDir(), "checkpoint.json")
	require.NoError(t, manager.ExportSession(ctx, sessionID, checkpoint, ExportOptions{}))
	imported, err := manager.ImportSession(ctx, checkpoint, ImportOptions{Name: "imported"})
	require.NoError(t, err)

	got, err := manager.GetMessagesWithCompaction(ctx, imported.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"message 1", "message 2", "message 3", "message 4", "message 5", "message 6"}, messageContents(got))
}

// TestGetMessagesWithCompaction_OrdersByConversation verifies summaries are ordered by the stored
// conversation, not by message IDs: messages saved at the same time can get their IDs in another
// order than their times.
func TestGetMessagesWithCompaction_OrdersByConversation(t *testing.T) {
	t.Parallel()

	storage, err := NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	manager := NewManager(storage, t.TempDir(), 10, nil)
	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "order", Model: "m", Provider: "anthropic"})
	require.NoError(t, err)

	start := time.Now()
	ids := map[int]int64{}
	for _, n := range []int{3, 2, 1, 4} {
		msg := &Message{SessionID: sess.ID, Role: RoleUser, Content: fmt.Sprintf("message %d", n), CreatedAt: start.Add(time.Duration(n) * time.Second)}
		require.NoError(t, storage.AddMessage(ctx, msg))
		ids[n] = msg.ID
	}
	require.Greater(t, ids[1], ids[3], "the IDs are not in conversation order")
	for _, n := range []int{1, 3} {
		require.NoError(t, storage.StoreSummary(ctx, testSummary(sess.ID, fmt.Sprintf("summary %d", n), []*Message{{ID: ids[n]}})))
	}
	require.NoError(t, storage.ArchiveMessages(ctx, []int64{ids[1], ids[2], ids[3]}))

	got, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"summary 1", "message 2", "summary 3", "message 4"}, messageContents(got))
}

// TestGetMessagesWithCompaction_LateActiveMessageKeepsItsPlace verifies a message that was saved
// after later messages were already compacted comes before their summary: it is the older one.
func TestGetMessagesWithCompaction_LateActiveMessageKeepsItsPlace(t *testing.T) {
	t.Parallel()

	manager, storage, messages := newCommitTestSession(t)
	ctx := context.Background()
	sessionID := messages[0].SessionID
	require.NoError(t, storage.CommitCompaction(ctx, testSummary(sessionID, "summary", messages[:4])))
	late := &Message{SessionID: sessionID, Role: RoleUser, Content: "late", CreatedAt: messages[0].CreatedAt.Add(-time.Second)}
	require.NoError(t, storage.AddMessage(ctx, late))

	got, err := manager.GetMessagesWithCompaction(ctx, sessionID, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"late", "summary", "message 5", "message 6"}, messageContents(got))
}

// TestCombineConversation_NewActiveMessagesComeLast verifies active messages that another process
// stored after the stored messages were read come last, in their order.
func TestCombineConversation_NewActiveMessagesComeLast(t *testing.T) {
	t.Parallel()

	stored := []*Message{{ID: 7, Content: "first"}, {ID: 3, Content: "second"}}
	active := []*Message{stored[1], {ID: 9, Content: "new"}, {ID: 8, Content: "newer"}}
	summary := &Message{ID: -1, IsSummary: true, Summarizes: []int64{7}, Content: "summary"}

	got := combineConversation(stored, []*Message{summary}, nil, active)

	assert.Equal(t, []string{"summary", "second", "new", "newer"}, messageContents(got))
}

// TestGetCompactConfig_AISummaryIsOptIn verifies auto-compact does not send the messages to an AI
// provider to summarize them unless atmos.yaml enables it.
func TestGetCompactConfig_AISummaryIsOptIn(t *testing.T) {
	t.Parallel()

	for _, enabled := range []bool{false, true} {
		atmosConfig := &schema.AtmosConfiguration{}
		atmosConfig.AI.Sessions.AutoCompact.Enabled = true
		atmosConfig.AI.Sessions.AutoCompact.UseAISummary = enabled

		config := (&Manager{atmosConfig: atmosConfig}).getCompactConfig()

		assert.True(t, config.Enabled)
		assert.Equal(t, enabled, config.UseAISummary)
	}
}

// TestCombineConversation_SummariesOfNewMessagesComeLast verifies a summary of messages that another
// process stored and compacted after the stored messages were read comes after them.
func TestCombineConversation_SummariesOfNewMessagesComeLast(t *testing.T) {
	t.Parallel()

	stored := []*Message{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4, Content: "recent"}}
	summaries := []*Message{
		{ID: -1, IsSummary: true, Summarizes: []int64{1, 2}, Content: "summary 1-2"},
		{ID: -1, IsSummary: true, Summarizes: []int64{7, 8}, Content: "summary 7-8"},
		{ID: -1, IsSummary: true, Summarizes: []int64{3}, Content: "summary 3"},
	}

	got := combineConversation(stored, summaries, nil, stored[3:])

	assert.Equal(t, []string{"summary 1-2", "summary 3", "recent", "summary 7-8"}, messageContents(got))
}

// hookedStorage runs a hook before it reads the active messages or adds a message, to act as another
// process at that moment.
type hookedStorage struct {
	Storage
	beforeActive func()
	beforeAdd    func()
}

func (s *hookedStorage) GetActiveMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	if s.beforeActive != nil {
		s.beforeActive()
	}
	return s.Storage.GetActiveMessages(ctx, sessionID, limit)
}

func (s *hookedStorage) AddMessage(ctx context.Context, message *Message) error {
	if s.beforeAdd != nil {
		s.beforeAdd()
	}
	return s.Storage.AddMessage(ctx, message)
}

// TestGetMessagesWithCompaction_CompactedDuringRead verifies a message that another process saves and
// compacts while the conversation is read is ordered by its own time: its summary comes before later
// messages and after earlier ones.
func TestGetMessagesWithCompaction_CompactedDuringRead(t *testing.T) {
	t.Parallel()

	start := time.Now()
	for _, tt := range []struct {
		name  string
		saved time.Time
		want  []string
	}{
		{"earlier message", start.Add(-time.Minute), []string{"summary", "first", "second"}},
		{"later message", start.Add(time.Minute), []string{"first", "second", "summary"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			manager := newContextTestManager(t, t.TempDir(), &schema.AtmosConfiguration{})
			ctx := context.Background()
			sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "race", Model: "m", Provider: "anthropic"})
			require.NoError(t, err)
			storage := manager.storage
			for i, content := range []string{"first", "second"} {
				require.NoError(t, storage.AddMessage(ctx, &Message{
					SessionID: sess.ID, Role: RoleUser, Content: content, CreatedAt: start.Add(time.Duration(i) * time.Second),
				}))
			}
			manager.storage = &hookedStorage{Storage: storage, beforeActive: func() {
				msg := &Message{SessionID: sess.ID, Role: RoleUser, Content: "other", CreatedAt: tt.saved}
				require.NoError(t, storage.AddMessage(ctx, msg))
				require.NoError(t, storage.StoreSummary(ctx, testSummary(sess.ID, "summary", []*Message{msg})))
				require.NoError(t, storage.ArchiveMessages(ctx, []int64{msg.ID}))
			}}

			got, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
			require.NoError(t, err)

			contents := messageContents(got)
			for i := range contents {
				contents[i] = strings.TrimPrefix(contents[i], summaryHeader)
			}
			assert.Equal(t, tt.want, contents)
		})
	}
}
