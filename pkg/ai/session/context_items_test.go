package session

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	assert.Equal(t, "source instructions", target.extractContext(ctx, imported.ID).ProjectInstructions,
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

	exported := manager.extractContext(ctx, sess.ID)
	assert.ElementsMatch(t, []string{"a.yaml", "b.yaml"}, exported.FilesAccessed)
	assert.Equal(t, "rules", exported.ProjectInstructions)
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

// TestExtractContext_ContextReadFailureKeepsInstructions verifies a failure to read the stored
// session context still exports the project instructions and working directory.
func TestExtractContext_ContextReadFailureKeepsInstructions(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("project rules"), 0o600))
	manager := newContextTestManager(t, projectDir, nil)
	sess := createSessionWithMessages(t, manager, "broken-context")
	ctx := context.Background()
	_, err := sqliteDB(t, manager).ExecContext(ctx, `DROP TABLE session_context`)
	require.NoError(t, err)

	extracted := manager.extractContext(ctx, sess.ID)
	assert.Equal(t, "project rules", extracted.ProjectInstructions)
	assert.NotEmpty(t, extracted.WorkingDirectory)
	assert.Empty(t, extracted.FilesAccessed)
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
