package session

import (
	"context"
	"database/sql"
	"fmt"
	"os"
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

// newContextTestManager returns a manager for a project directory that may hold an ATMOS.md.
func newContextTestManager(t *testing.T, projectDir string, atmosConfig *schema.AtmosConfiguration) *Manager {
	t.Helper()
	storage, err := NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	return NewManager(storage, projectDir, DefaultMaxSessions, atmosConfig)
}

// contextValues maps the context keys of items to their values.
func contextValues(items []*ContextItem) map[string]string {
	values := make(map[string]string, len(items))
	for _, item := range items {
		values[item.ContextType+"/"+item.ContextKey] = item.ContextValue
	}
	return values
}

// createSessionWithMessages creates a session with one exchange.
func createSessionWithMessages(t *testing.T, manager *Manager, name string) *Session {
	t.Helper()
	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: name, Model: "test-model", Provider: "anthropic"})
	require.NoError(t, err)
	require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleUser, "question"))
	require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleAssistant, "answer"))
	return sess
}

func TestExportSession_ContextIncludesProjectInstructions(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("# Rules\n\nUse dev first."), 0o600))
	manager := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, manager, "with-context")
	ctx := context.Background()

	withContext := filepath.Join(t.TempDir(), "with.json")
	require.NoError(t, manager.ExportSessionByName(ctx, "with-context", withContext, ExportOptions{IncludeContext: true}))
	checkpoint, err := loadCheckpoint(withContext)
	require.NoError(t, err)
	require.NotNil(t, checkpoint.Context)
	assert.Equal(t, "# Rules\n\nUse dev first.", checkpoint.Context.ProjectInstructions)

	// Negative path: without --context no project context is exported.
	withoutContext := filepath.Join(t.TempDir(), "without.json")
	require.NoError(t, manager.ExportSessionByName(ctx, "with-context", withoutContext, ExportOptions{IncludeContext: false}))
	checkpoint, err = loadCheckpoint(withoutContext)
	require.NoError(t, err)
	assert.Nil(t, checkpoint.Context)
}

func TestExportSession_ContextUsesConfiguredInstructionsFile(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "docs", "AI.md"), []byte("custom file"), 0o600))
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.AI.Instructions.FilePath = filepath.Join("docs", "AI.md")
	manager := newContextTestManager(t, projectDir, atmosConfig)

	assert.Equal(t, "custom file", manager.loadProjectInstructions(context.Background()))
}

func TestImportSession_HonorsContextOption(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("source instructions"), 0o600))
	source := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, source, "shared")
	ctx := context.Background()
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, source.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	// The target project has no ATMOS.md of its own.
	target := newContextTestManager(t, t.TempDir(), nil)

	imported, err := target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "with-context", IncludeContext: true})
	require.NoError(t, err)
	items, err := target.GetContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "source instructions", contextValues(items)[ContextTypeATMOSMD+"/"+ContextKeyProjectInstructions])
	reExported, err := target.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "source instructions", reExported.ProjectInstructions,
		"re-exporting keeps the imported instructions when the project has none")

	// Negative path: --context=false imports the conversation only.
	imported, err = target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "without-context", IncludeContext: false})
	require.NoError(t, err)
	items, err = target.GetContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.Equal(t, 2, imported.MessageCount)
}

func TestImportContext_AllFields(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	sess := createSessionWithMessages(t, manager, "fields")
	ctx := context.Background()

	require.NoError(t, manager.importContext(ctx, sess.ID, nil))
	require.NoError(t, manager.importContext(ctx, sess.ID, &CheckpointContext{
		ProjectInstructions: "rules",
		WorkingDirectory:    "work",
		FilesAccessed:       []string{"a.yaml", "b.yaml"},
	}))

	items, err := manager.GetContext(ctx, sess.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		ContextTypeATMOSMD + "/" + ContextKeyProjectInstructions: "rules",
		ContextTypeSetting + "/" + ContextKeyWorkingDirectory:    "work",
		ContextTypeFileAccessed + "/a.yaml":                      "a.yaml",
		ContextTypeFileAccessed + "/b.yaml":                      "b.yaml",
	}, contextValues(items))

	exported, err := manager.extractContext(ctx, sess.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a.yaml", "b.yaml"}, exported.FilesAccessed)
	assert.Equal(t, "rules", exported.ProjectInstructions)
	assert.Equal(t, "work", exported.WorkingDirectory, "the imported working directory is kept")
}

// sqliteDB returns the database of the manager's SQLite storage, so a test can make one table
// fail without mocking the storage.
func sqliteDB(t *testing.T, manager *Manager) *sql.DB {
	t.Helper()
	storage, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok, "the test manager uses SQLite storage")
	return storage.db
}

// TestImportSession_ContextWriteFailureRollsBack verifies a failed context write fails the
// import and removes the half-imported session instead of leaving it without its context.
func TestImportSession_ContextWriteFailureRollsBack(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("source instructions"), 0o600))
	source := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, source, "shared")
	ctx := context.Background()
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, source.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	target := newContextTestManager(t, t.TempDir(), nil)
	_, err := sqliteDB(t, target).ExecContext(ctx,
		`CREATE TRIGGER fail_context BEFORE INSERT ON session_context BEGIN SELECT RAISE(FAIL, 'context write failed'); END`)
	require.NoError(t, err)

	_, err = target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "with-context", IncludeContext: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to import session context")
	sessions, err := target.ListSessions(ctx)
	require.NoError(t, err)
	assert.Empty(t, sessions, "the failed import is rolled back")

	// Negative path: without --context the context table is not written, so the import succeeds.
	imported, err := target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "without-context", IncludeContext: false})
	require.NoError(t, err)
	assert.Equal(t, 2, imported.MessageCount)
}

// TestExportSession_ContextReadFailureFails verifies a failure to read the stored session
// context fails an export with --context instead of silently writing a checkpoint without it.
// An export without --context does not read it and still succeeds.
func TestExportSession_ContextReadFailureFails(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	createSessionWithMessages(t, manager, "broken-context")
	ctx := context.Background()
	_, err := sqliteDB(t, manager).ExecContext(ctx, `DROP TABLE session_context`)
	require.NoError(t, err)

	err = manager.ExportSessionByName(ctx, "broken-context", filepath.Join(t.TempDir(), "with.json"), ExportOptions{IncludeContext: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read session context")

	require.NoError(t, manager.ExportSessionByName(ctx, "broken-context", filepath.Join(t.TempDir(), "without.json"),
		ExportOptions{IncludeContext: false}))
}

// TestExtractContext_KeepsImportedWorkingDirectory verifies re-exporting an imported session
// keeps the working directory from its checkpoint, while a session without one uses the
// current directory.
func TestExtractContext_KeepsImportedWorkingDirectory(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	ctx := context.Background()
	imported := createSessionWithMessages(t, manager, "imported")
	require.NoError(t, manager.importContext(ctx, imported.ID, &CheckpointContext{WorkingDirectory: "/source/project"}))

	extracted, err := manager.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "/source/project", extracted.WorkingDirectory)

	fresh := createSessionWithMessages(t, manager, "fresh")
	extracted, err = manager.extractContext(ctx, fresh.ID)
	require.NoError(t, err)
	wd, err := os.Getwd()
	require.NoError(t, err)
	assert.Equal(t, wd, extracted.WorkingDirectory)
}

// TestLoadProjectInstructions_UnreadableFileIsSkipped verifies an ATMOS.md that exists but
// cannot be read is skipped (exported as no instructions) instead of failing the export.
func TestLoadProjectInstructions_UnreadableFileIsSkipped(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	// A directory named ATMOS.md passes the existence check but cannot be read as a file.
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "ATMOS.md"), 0o755))
	manager := newContextTestManager(t, projectDir, nil)

	assert.Empty(t, manager.loadProjectInstructions(context.Background()))
}

// TestImportSession_FailedOverwriteKeepsOriginal verifies an import that replaces an existing
// session deletes it only after the import succeeded: a failed context write leaves the
// original session and its messages in place.
func TestImportSession_FailedOverwriteKeepsOriginal(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("instructions"), 0o600))
	manager := newContextTestManager(t, projectDir, nil)
	ctx := context.Background()
	original := createSessionWithMessages(t, manager, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	_, err := sqliteDB(t, manager).ExecContext(ctx,
		`CREATE TRIGGER fail_context BEFORE INSERT ON session_context BEGIN SELECT RAISE(FAIL, 'context write failed'); END`)
	require.NoError(t, err)

	_, err = manager.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", IncludeContext: true, OverwriteExisting: true})
	require.Error(t, err)

	sessions, err := manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1, "only the original session remains")
	assert.Equal(t, original.ID, sessions[0].ID)
	messages, err := manager.GetMessages(ctx, original.ID, 0)
	require.NoError(t, err)
	require.Len(t, messages, 2)
	assert.Equal(t, "question", messages[0].Content)
	assert.Equal(t, "answer", messages[1].Content)

	// Negative path: a successful overwrite replaces the original.
	replaced, err := manager.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", IncludeContext: false, OverwriteExisting: true})
	require.NoError(t, err)
	sessions, err = manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, replaced.ID, sessions[0].ID)
	assert.NotEqual(t, original.ID, replaced.ID)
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

// TestCombineMessagesAndSummaries_LabelsSummaries verifies a summary is a user message, because
// Anthropic rejects a conversation that starts with an assistant message, and that its text
// always says once that it is a summary, so it is not taken for a request of the user.
func TestCombineMessagesAndSummaries_LabelsSummaries(t *testing.T) {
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
		got := (&Manager{}).combineMessagesAndSummaries(
			[]*Summary{{MessageRange: "Messages 1-4", SummaryContent: tt.content}},
			[]*Message{{ID: 5, Role: RoleAssistant, Content: "recent"}},
			&CompactConfig{ShowSummaryMarkers: tt.markers},
		)
		require.Len(t, got, 2)
		assert.Equal(t, RoleUser, got[0].Role)
		assert.Equal(t, tt.want, got[0].Content)
		assert.True(t, got[0].IsSummary)
		assert.Equal(t, "recent", got[1].Content)
	}
}
