package session

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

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
		id, err := manager.SaveMessage(ctx, sess.ID, RoleUser, fmt.Sprintf("message %d", i))
		require.NoError(t, err)
		require.Positive(t, id)
	}
	storage, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok)
	active, err := storage.GetActiveMessages(ctx, sess.ID, 0)
	require.NoError(t, err)
	require.Len(t, active, 6)
	return manager, storage, active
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
