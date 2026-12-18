package session

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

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
// that stored its summary but failed to archive the messages it replaces never sends that
// conversation twice: the summary is ignored while its messages are still active, and once a
// later compaction succeeds, only the newest summary of those messages is used. Disjoint
// summaries are all kept.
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

	// The archive write fails after each compaction stored its summary.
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
	require.Len(t, stored, 2, "precondition: both failed compactions left a summary behind")

	// A later compaction of the same messages succeeds: only its summary is used.
	_, err = db.Exec("DROP TRIGGER fail_archive")
	require.NoError(t, err)
	messages, err := manager.GetMessagesWithCompaction(ctx, sess.ID, 0)
	require.NoError(t, err)
	summaries, contents := split(messages)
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
