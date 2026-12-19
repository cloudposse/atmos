package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Pure Go SQLite driver

	errUtils "github.com/cloudposse/atmos/errors"
)

const (
	// DefaultDirPerms is the default permissions for creating storage directories.
	defaultDirPerms = 0o755

	// These two constants bound how long NewSQLiteStorage retries a pragma that
	// fails with "database is locked". PRAGMA journal_mode = WAL briefly needs
	// exclusive access to switch modes, and this pure-Go driver (modernc.org/sqlite)
	// doesn't consistently honor PRAGMA busy_timeout for that specific one-time
	// switch when two processes open the same new database file at once (e.g. two
	// `atmos ai exec --session <same-name>` invocations) -- so this loop is a
	// driver-level-agnostic backstop on top of busy_timeout, not a replacement for it.
	pragmaRetryAttempts = 20
	pragmaRetryDelay    = 100 * time.Millisecond
)

// execPragmaWithRetry runs a PRAGMA statement, retrying on "database is locked"
// for up to pragmaRetryAttempts*pragmaRetryDelay before giving up.
func execPragmaWithRetry(db *sql.DB, pragma string) error {
	var err error
	for attempt := 0; attempt < pragmaRetryAttempts; attempt++ {
		_, err = db.Exec(pragma)
		if err == nil {
			return nil
		}
		if !strings.Contains(strings.ToLower(err.Error()), "database is locked") {
			return err
		}
		time.Sleep(pragmaRetryDelay)
	}
	return err
}

// SQLiteStorage implements Storage using SQLite.
type SQLiteStorage struct {
	db   *sql.DB
	path string
}

// NewSQLiteStorage creates a new SQLite storage backend.
func NewSQLiteStorage(storagePath string) (*SQLiteStorage, error) {
	// Ensure directory exists.
	dir := filepath.Dir(storagePath)
	if err := os.MkdirAll(dir, defaultDirPerms); err != nil {
		return nil, fmt.Errorf("failed to create storage directory: %w", err)
	}

	// Open database.
	db, err := sql.Open("sqlite", storagePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Configure connection.
	db.SetMaxOpenConns(1) // SQLite works best with single connection

	// Enable performance optimizations. busy_timeout must be set FIRST: it's
	// the only pragma here that governs how this connection behaves when it
	// loses a lock race, and journal_mode = WAL itself briefly needs exclusive
	// access to switch modes -- with busy_timeout applied after it, a second
	// concurrent opener (e.g. two `atmos ai exec --session <same-name>`
	// processes) could fail the WAL switch with SQLITE_BUSY instead of
	// waiting for the winner to finish.
	pragmas := []string{
		"PRAGMA busy_timeout = 5000",   // Wait up to 5s if database is locked
		"PRAGMA foreign_keys = ON",     // Required for cascade deletes
		"PRAGMA journal_mode = WAL",    // Write-Ahead Logging: faster, non-blocking writes
		"PRAGMA synchronous = NORMAL",  // Reduce fsyncs while maintaining crash safety
		"PRAGMA cache_size = -64000",   // 64MB cache (negative = KB, positive = pages)
		"PRAGMA temp_store = MEMORY",   // Store temp tables in memory
		"PRAGMA mmap_size = 268435456", // 256MB memory-mapped I/O for faster reads
	}

	for _, pragma := range pragmas {
		if err := execPragmaWithRetry(db, pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%w %q: %w", errUtils.ErrAISQLitePragmaFailed, pragma, err)
		}
	}

	storage := &SQLiteStorage{
		db:   db,
		path: storagePath,
	}

	// Run migrations.
	if err := storage.Migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	return storage, nil
}

// Migrate creates or updates the database schema.
func (s *SQLiteStorage) Migrate() error {
	for _, migration := range schemaMigrations() {
		if _, err := s.db.Exec(migration); err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}
	}
	if err := s.addMessageProvider(); err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}
	// A database that already had the column, such as a new one, gets the trigger here.
	if _, err := s.db.Exec(messageProviderTrigger); err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}
	return nil
}

// messageProviderTrigger sets the provider of a message that an earlier version adds to a database
// with the provider column. That version does not store it, so the message gets the provider its
// session has at that moment, and a later provider switch does not change whose message it is.
const messageProviderTrigger = `CREATE TRIGGER IF NOT EXISTS set_message_provider AFTER INSERT ON messages
	WHEN NEW.provider = '' AND NEW.role <> 'system'
	BEGIN
		UPDATE messages
		SET provider = COALESCE((SELECT provider FROM sessions WHERE id = NEW.session_id), '')
		WHERE id = NEW.id;
	END`

// addMessageProvider adds the provider of messages to a database that an earlier version created.
func (s *SQLiteStorage) addMessageProvider() error {
	exists, err := s.hasMessageProvider()
	if err != nil || exists {
		return err
	}
	return s.createMessageProvider()
}

// createMessageProvider adds the provider column to messages. The stored messages get the provider
// their session has now: which other providers a session used was not stored. The column, these
// providers and the trigger are committed together, so no process sees the column without the
// providers of the stored messages, or adds a message to it that gets none.
func (s *SQLiteStorage) createMessageProvider() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // No-op after a commit.

	if _, err := tx.Exec(`ALTER TABLE messages ADD COLUMN provider TEXT NOT NULL DEFAULT ''`); err != nil {
		// Another process that opened the database at the same time added the column first.
		if strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
			return nil
		}
		return fmt.Errorf("failed to add the provider of messages: %w", err)
	}
	if _, err := tx.Exec(`UPDATE messages
	          SET provider = COALESCE((SELECT provider FROM sessions WHERE sessions.id = messages.session_id), '')
	          WHERE role <> ?`, RoleSystem); err != nil {
		return fmt.Errorf("failed to set the provider of messages: %w", err)
	}
	if _, err := tx.Exec(messageProviderTrigger); err != nil {
		return fmt.Errorf("failed to create the trigger for the provider of messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit the provider of messages: %w", err)
	}
	return nil
}

// hasMessageProvider reports whether the messages table has the provider column.
func (s *SQLiteStorage) hasMessageProvider() (bool, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('messages') WHERE name = 'provider'`).Scan(&count); err != nil {
		return false, fmt.Errorf("failed to read the columns of messages: %w", err)
	}
	return count > 0, nil
}

// schemaMigrations returns the ordered list of DDL statements for the database schema.
func schemaMigrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			project_path TEXT NOT NULL,
			model TEXT NOT NULL,
			provider TEXT NOT NULL,
			skill TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			metadata TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_project_path ON sessions(project_path)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_name ON sessions(project_path, name)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_updated_at ON sessions(updated_at)`,

		`CREATE TABLE IF NOT EXISTS messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			provider TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL,
			archived BOOLEAN DEFAULT 0,
			FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_created_at ON messages(session_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_archived ON messages(session_id, archived)`,

		`CREATE TABLE IF NOT EXISTS session_context (
			session_id TEXT NOT NULL,
			context_type TEXT NOT NULL,
			context_key TEXT NOT NULL,
			context_value TEXT,
			FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_context_session_id ON session_context(session_id)`,
		`CREATE INDEX IF NOT EXISTS idx_context_type ON session_context(session_id, context_type)`,

		// Auto-compact: message_summaries table.
		`CREATE TABLE IF NOT EXISTS message_summaries (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			provider TEXT NOT NULL DEFAULT '',
			original_message_ids TEXT NOT NULL,
			message_range TEXT NOT NULL,
			summary_content TEXT NOT NULL,
			token_count INTEGER NOT NULL,
			compacted_at TIMESTAMP NOT NULL,
			FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_summaries_session ON message_summaries(session_id)`,
		`CREATE INDEX IF NOT EXISTS idx_summaries_compacted_at ON message_summaries(session_id, compacted_at)`,
	}
}

// CreateSession creates a new session.
func (s *SQLiteStorage) CreateSession(ctx context.Context, session *Session) error {
	metadataJSON, err := json.Marshal(session.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	query := `INSERT INTO sessions (id, name, project_path, model, provider, skill, created_at, updated_at, metadata)
	          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`

	_, err = s.db.ExecContext(
		ctx, query,
		session.ID,
		session.Name,
		session.ProjectPath,
		session.Model,
		session.Provider,
		session.Skill,
		session.CreatedAt,
		session.UpdatedAt,
		string(metadataJSON),
	)
	if err != nil {
		return fmt.Errorf("failed to insert session: %w", err)
	}

	return nil
}

// GetSession retrieves a session by ID.
func (s *SQLiteStorage) GetSession(ctx context.Context, id string) (*Session, error) {
	query := `SELECT id, name, project_path, model, provider, skill, created_at, updated_at, metadata
	          FROM sessions WHERE id = ?`

	var session Session
	var metadataJSON string

	err := s.db.QueryRowContext(ctx, query, id).Scan(
		&session.ID,
		&session.Name,
		&session.ProjectPath,
		&session.Model,
		&session.Provider,
		&session.Skill,
		&session.CreatedAt,
		&session.UpdatedAt,
		&metadataJSON,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, errUtils.ErrAISessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query session: %w", err)
	}

	// Unmarshal metadata.
	if metadataJSON != "" {
		if err := json.Unmarshal([]byte(metadataJSON), &session.Metadata); err != nil {
			return nil, fmt.Errorf("failed to unmarshal metadata: %w", err)
		}
	}

	return &session, nil
}

// GetSessionByName retrieves a session by name and project path.
func (s *SQLiteStorage) GetSessionByName(ctx context.Context, projectPath, name string) (*Session, error) {
	query := `SELECT id, name, project_path, model, provider, skill, created_at, updated_at, metadata
	          FROM sessions WHERE project_path = ? AND name = ?
	          ORDER BY updated_at DESC LIMIT 1`

	var session Session
	var metadataJSON string

	err := s.db.QueryRowContext(ctx, query, projectPath, name).Scan(
		&session.ID,
		&session.Name,
		&session.ProjectPath,
		&session.Model,
		&session.Provider,
		&session.Skill,
		&session.CreatedAt,
		&session.UpdatedAt,
		&metadataJSON,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, errUtils.ErrAISessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query session: %w", err)
	}

	// Unmarshal metadata.
	if metadataJSON != "" {
		if err := json.Unmarshal([]byte(metadataJSON), &session.Metadata); err != nil {
			return nil, fmt.Errorf("failed to unmarshal metadata: %w", err)
		}
	}

	return &session, nil
}

// ListSessions returns all sessions for a project.
func (s *SQLiteStorage) ListSessions(ctx context.Context, projectPath string, limit int) ([]*Session, error) {
	query := `SELECT s.id, s.name, s.project_path, s.model, s.provider, s.skill, s.created_at, s.updated_at, s.metadata, COALESCE(COUNT(m.id), 0) as message_count
	          FROM sessions s
	          LEFT JOIN messages m ON s.id = m.session_id
	          WHERE s.project_path = ?
	          GROUP BY s.id
	          ORDER BY s.updated_at DESC
	          LIMIT ?`

	rows, err := s.db.QueryContext(ctx, query, projectPath, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query sessions: %w", err)
	}
	defer rows.Close()

	var sessions []*Session

	for rows.Next() {
		var session Session
		var metadataJSON string

		err := rows.Scan(
			&session.ID,
			&session.Name,
			&session.ProjectPath,
			&session.Model,
			&session.Provider,
			&session.Skill,
			&session.CreatedAt,
			&session.UpdatedAt,
			&metadataJSON,
			&session.MessageCount,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan session: %w", err)
		}

		// Unmarshal metadata.
		if metadataJSON != "" {
			if err := json.Unmarshal([]byte(metadataJSON), &session.Metadata); err != nil {
				return nil, fmt.Errorf("failed to unmarshal metadata: %w", err)
			}
		}

		sessions = append(sessions, &session)
	}

	// Check for errors from iterating over rows.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating sessions: %w", err)
	}

	return sessions, nil
}

// UpdateSession updates an existing session.
func (s *SQLiteStorage) UpdateSession(ctx context.Context, session *Session) error {
	return updateSession(ctx, s.db, session)
}

// updateSession updates a session on the database or inside a transaction.
func updateSession(ctx context.Context, db sqlExecer, session *Session) error {
	metadataJSON, err := json.Marshal(session.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	query := `UPDATE sessions SET name = ?, model = ?, provider = ?, skill = ?, updated_at = ?, metadata = ?
	          WHERE id = ?`

	result, err := db.ExecContext(
		ctx, query,
		session.Name,
		session.Model,
		session.Provider,
		session.Skill,
		session.UpdatedAt,
		string(metadataJSON),
		session.ID,
	)
	if err != nil {
		return fmt.Errorf("failed to update session: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rows == 0 {
		return errUtils.ErrAISessionNotFound
	}

	return nil
}

// DeleteSession deletes a session.
func (s *SQLiteStorage) DeleteSession(ctx context.Context, id string) error {
	return deleteSession(ctx, s.db, id)
}

// deleteSession deletes a session on the database or inside a transaction.
func deleteSession(ctx context.Context, db sqlExecer, id string) error {
	query := `DELETE FROM sessions WHERE id = ?`

	result, err := db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete session: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rows == 0 {
		return errUtils.ErrAISessionNotFound
	}

	return nil
}

// DeleteOldSessions deletes sessions older than the specified time.
func (s *SQLiteStorage) DeleteOldSessions(ctx context.Context, olderThan time.Time) (int, error) {
	query := `DELETE FROM sessions WHERE updated_at < ?`

	result, err := s.db.ExecContext(ctx, query, olderThan)
	if err != nil {
		return 0, fmt.Errorf("failed to delete old sessions: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get rows affected: %w", err)
	}

	return int(rows), nil
}

// AddMessage adds a message to a session.
func (s *SQLiteStorage) AddMessage(ctx context.Context, message *Message) error {
	query := `INSERT INTO messages (session_id, role, content, provider, created_at)
	          VALUES (?, ?, ?, ?, ?)`

	result, err := s.db.ExecContext(
		ctx, query,
		message.SessionID,
		message.Role,
		message.Content,
		message.Provider,
		message.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to insert message: %w", err)
	}

	// Get the inserted ID.
	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert ID: %w", err)
	}

	message.ID = id

	return nil
}

// GetMessages retrieves messages for a session.
func (s *SQLiteStorage) GetMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	var rows *sql.Rows
	var err error

	if limit > 0 {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, session_id, role, content, provider, created_at
			 FROM messages WHERE session_id = ?
			 ORDER BY created_at ASC LIMIT ?`, sessionID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, session_id, role, content, provider, created_at
			 FROM messages WHERE session_id = ?
			 ORDER BY created_at ASC`, sessionID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query messages: %w", err)
	}
	defer rows.Close()

	var messages []*Message

	for rows.Next() {
		var message Message

		err := rows.Scan(
			&message.ID,
			&message.SessionID,
			&message.Role,
			&message.Content,
			&message.Provider,
			&message.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan message: %w", err)
		}

		messages = append(messages, &message)
	}

	// Check for errors from iterating over rows.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating messages: %w", err)
	}

	return messages, nil
}

// GetMessageCount returns the number of messages in a session.
func (s *SQLiteStorage) GetMessageCount(ctx context.Context, sessionID string) (int, error) {
	query := `SELECT COUNT(*) FROM messages WHERE session_id = ?`

	var count int
	err := s.db.QueryRowContext(ctx, query, sessionID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count messages: %w", err)
	}

	return count, nil
}

// Close closes the database connection.
func (s *SQLiteStorage) Close() error {
	return s.db.Close()
}
