package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// The SQLite storage commits compactions atomically.
var _ compactionCommitter = (*SQLiteStorage)(nil)

// sqlExecer runs a statement on the database or inside a transaction.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ImportSession stores a session with its messages and context, and deletes the session it replaces,
// if any, in one transaction. Other processes find the whole session or none of it, and exactly one
// session by its name, also after a failure. It fails with ErrAISessionChanged when the replaced session
// was changed or deleted after its snapshot was taken.
func (s *SQLiteStorage) ImportSession(ctx context.Context, session *Session, messages []*Message, contextItems []*ContextItem, replaced *sessionSnapshot) error {
	defer perf.Track(nil, "session.SQLiteStorage.ImportSession")()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin session import: %w", err)
	}
	// A rollback after a successful commit does nothing.
	defer func() { _ = tx.Rollback() }()

	if err := insertImportedSession(ctx, tx, session, messages, contextItems); err != nil {
		return err
	}
	if replaced != nil {
		// The inserts above took the write lock, so the session cannot change between the check and the deletion.
		if err := checkUnchanged(ctx, tx, replaced); err != nil {
			return err
		}
		if err := deleteSession(ctx, tx, replaced.id); err != nil {
			return fmt.Errorf("failed to replace the existing session: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit session import: %w", err)
	}
	return nil
}

// sessionStateColumns selects the state of a session as one value. It covers everything that a chat or
// another command can change: the fields of the session, its messages and which of them are archived, its
// summaries and its context. The update time alone does not show a rename or a compaction.
const sessionStateColumns = `json_array(name, model, provider, skill, updated_at, metadata,
	(SELECT json_array(COUNT(*), MAX(id), SUM(COALESCE(archived, 0))) FROM messages WHERE session_id = sessions.id),
	(SELECT json_group_array(id) FROM message_summaries WHERE session_id = sessions.id),
	(SELECT json_group_array(json_array(context_type, context_key, context_value)) FROM session_context WHERE session_id = sessions.id))`

// SnapshotSession returns the session with the given name and its state, or nil when there is none. One
// statement reads everything, so no change of another process falls between two reads.
func (s *SQLiteStorage) SnapshotSession(ctx context.Context, projectPath, name string) (*sessionSnapshot, error) {
	defer perf.Track(nil, "session.SQLiteStorage.SnapshotSession")()

	snapshot := &sessionSnapshot{name: name}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, `+sessionStateColumns+` FROM sessions WHERE project_path = ? AND name = ? ORDER BY updated_at DESC LIMIT 1`,
		projectPath, name).Scan(&snapshot.id, &snapshot.state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // No session has the name.
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query session: %w", err)
	}
	return snapshot, nil
}

// checkUnchanged returns ErrAISessionChanged when the session does not have the state of the snapshot
// anymore, or does not exist.
func checkUnchanged(ctx context.Context, tx *sql.Tx, snapshot *sessionSnapshot) error {
	var state string
	err := tx.QueryRowContext(ctx, `SELECT `+sessionStateColumns+` FROM sessions WHERE id = ?`, snapshot.id).Scan(&state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to check the existing session: %w", err)
	}
	if err != nil || state != snapshot.state {
		return fmt.Errorf("%w: session '%s' was used during the import, so it was not replaced; close the chats that use it and import again",
			errUtils.ErrAISessionChanged, snapshot.name)
	}
	return nil
}

// insertImportedSession stores a session with its messages and context.
func insertImportedSession(ctx context.Context, db sqlExecer, session *Session, messages []*Message, contextItems []*ContextItem) error {
	if err := insertSession(ctx, db, session); err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}
	for _, message := range messages {
		if err := insertMessage(ctx, db, message); err != nil {
			return fmt.Errorf("failed to import message: %w", err)
		}
	}
	for _, item := range contextItems {
		if err := insertContext(ctx, db, item); err != nil {
			return fmt.Errorf("failed to import session context: %w", err)
		}
	}
	return nil
}

// insertSession stores a session on the database or inside a transaction.
func insertSession(ctx context.Context, db sqlExecer, session *Session) error {
	metadataJSON, err := json.Marshal(session.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	query := `INSERT INTO sessions (id, name, project_path, model, provider, skill, created_at, updated_at, metadata)
	          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`

	_, err = db.ExecContext(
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

// insertMessage stores a message and sets its ID, on the database or inside a transaction.
func insertMessage(ctx context.Context, db sqlExecer, message *Message) error {
	query := `INSERT INTO messages (session_id, role, content, provider, created_at)
	          VALUES (?, ?, ?, ?, ?)`

	result, err := db.ExecContext(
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

// CommitCompaction archives the messages a summary replaces and stores the summary in one
// transaction. Several processes can compact the same session (a chat and an `atmos ai ask`
// with the same --session), each from its own view of the conversation: the transaction is
// rolled back with ErrAICompactConflict unless every message is still active, so no message is
// ever covered by two summaries. The archive comes first because it takes the write lock, which
// makes the check and the insert one step for other processes too.
func (s *SQLiteStorage) CommitCompaction(ctx context.Context, summary *Summary) error {
	defer perf.Track(nil, "session.SQLiteStorage.CommitCompaction")()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin compaction: %w", err)
	}
	// A rollback after a successful commit does nothing.
	defer func() { _ = tx.Rollback() }()

	if err := archiveActiveMessages(ctx, tx, summary.OriginalMessageIDs); err != nil {
		return err
	}
	if err := insertSummary(ctx, tx, summary); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit compaction: %w", err)
	}
	return nil
}

// archiveActiveMessages archives messages and returns ErrAICompactConflict when any of them is
// no longer active.
func archiveActiveMessages(ctx context.Context, db sqlExecer, messageIDs []int64) error {
	if len(messageIDs) == 0 {
		return nil
	}

	// Build query with placeholders.
	var query strings.Builder
	query.WriteString(`UPDATE messages SET archived = 1 WHERE COALESCE(archived, 0) = 0 AND id IN (`)
	params := make([]any, len(messageIDs))
	for i, id := range messageIDs {
		if i > 0 {
			query.WriteString(", ")
		}
		query.WriteString("?")
		params[i] = id
	}
	query.WriteString(")")

	result, err := db.ExecContext(ctx, query.String(), params...)
	if err != nil {
		return fmt.Errorf("failed to archive messages: %w", err)
	}
	archived, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to count archived messages: %w", err)
	}
	if archived != int64(len(messageIDs)) {
		return errUtils.ErrAICompactConflict
	}
	return nil
}

// StoreSummary stores a message summary.
func (s *SQLiteStorage) StoreSummary(ctx context.Context, summary *Summary) error {
	return insertSummary(ctx, s.db, summary)
}

// insertSummary inserts a message summary.
func insertSummary(ctx context.Context, db sqlExecer, summary *Summary) error {
	// Convert message IDs to JSON.
	messageIDsJSON, err := json.Marshal(summary.OriginalMessageIDs)
	if err != nil {
		return fmt.Errorf("failed to marshal message IDs: %w", err)
	}

	query := `INSERT INTO message_summaries (id, session_id, provider, original_message_ids, message_range, summary_content, token_count, compacted_at)
	          VALUES (?, ?, ?, ?, ?, ?, ?, ?)`

	_, err = db.ExecContext(
		ctx, query,
		summary.ID,
		summary.SessionID,
		summary.Provider,
		string(messageIDsJSON),
		summary.MessageRange,
		summary.SummaryContent,
		summary.TokenCount,
		summary.CompactedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to insert summary: %w", err)
	}

	return nil
}

// GetSummaries retrieves all summaries for a session.
func (s *SQLiteStorage) GetSummaries(ctx context.Context, sessionID string) ([]*Summary, error) {
	query := `SELECT id, session_id, provider, original_message_ids, message_range, summary_content, token_count, compacted_at
	          FROM message_summaries
	          WHERE session_id = ?
	          ORDER BY compacted_at ASC`

	rows, err := s.db.QueryContext(ctx, query, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to query summaries: %w", err)
	}
	defer rows.Close()

	var summaries []*Summary

	for rows.Next() {
		var summary Summary
		var messageIDsJSON string

		err := rows.Scan(
			&summary.ID,
			&summary.SessionID,
			&summary.Provider,
			&messageIDsJSON,
			&summary.MessageRange,
			&summary.SummaryContent,
			&summary.TokenCount,
			&summary.CompactedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan summary: %w", err)
		}

		// Unmarshal message IDs.
		if err := json.Unmarshal([]byte(messageIDsJSON), &summary.OriginalMessageIDs); err != nil {
			return nil, fmt.Errorf("failed to unmarshal message IDs: %w", err)
		}

		summaries = append(summaries, &summary)
	}

	// Check for errors from iterating over rows.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating summaries: %w", err)
	}

	return summaries, nil
}

// ArchiveMessages marks messages as archived.
func (s *SQLiteStorage) ArchiveMessages(ctx context.Context, messageIDs []int64) error {
	if len(messageIDs) == 0 {
		return nil
	}

	// Build query with placeholders.
	query := `UPDATE messages SET archived = 1 WHERE id IN (`
	params := make([]interface{}, len(messageIDs))
	for i, id := range messageIDs {
		if i > 0 {
			query += ", "
		}
		query += "?"
		params[i] = id
	}
	query += ")"

	_, err := s.db.ExecContext(ctx, query, params...)
	if err != nil {
		return fmt.Errorf("failed to archive messages: %w", err)
	}

	return nil
}

// GetActiveMessages retrieves non-archived messages for a session.
func (s *SQLiteStorage) GetActiveMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	query := `SELECT id, session_id, role, content, provider, created_at, COALESCE(archived, 0) as archived
	          FROM messages
	          WHERE session_id = ? AND COALESCE(archived, 0) = 0
	          ORDER BY created_at ASC`

	if limit > 0 {
		query = fmt.Sprintf("%s LIMIT %d", query, limit)
	}

	rows, err := s.db.QueryContext(ctx, query, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to query active messages: %w", err)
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
			&message.Archived,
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

// AddContext adds a context item to a session.
func (s *SQLiteStorage) AddContext(ctx context.Context, item *ContextItem) error {
	return insertContext(ctx, s.db, item)
}

// insertContext stores a context item on the database or inside a transaction.
func insertContext(ctx context.Context, db sqlExecer, item *ContextItem) error {
	query := `INSERT INTO session_context (session_id, context_type, context_key, context_value)
	          VALUES (?, ?, ?, ?)`

	_, err := db.ExecContext(
		ctx, query,
		item.SessionID,
		item.ContextType,
		item.ContextKey,
		item.ContextValue,
	)
	if err != nil {
		return fmt.Errorf("failed to insert context: %w", err)
	}

	return nil
}

// GetContext retrieves all context items for a session.
func (s *SQLiteStorage) GetContext(ctx context.Context, sessionID string) ([]*ContextItem, error) {
	query := `SELECT session_id, context_type, context_key, context_value
	          FROM session_context WHERE session_id = ?`

	rows, err := s.db.QueryContext(ctx, query, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to query context: %w", err)
	}
	defer rows.Close()

	var items []*ContextItem

	for rows.Next() {
		var item ContextItem

		err := rows.Scan(
			&item.SessionID,
			&item.ContextType,
			&item.ContextKey,
			&item.ContextValue,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan context: %w", err)
		}

		items = append(items, &item)
	}

	// Check for errors from iterating over rows.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating context: %w", err)
	}

	return items, nil
}

// DeleteContext deletes all context items for a session.
func (s *SQLiteStorage) DeleteContext(ctx context.Context, sessionID string) error {
	query := `DELETE FROM session_context WHERE session_id = ?`

	_, err := s.db.ExecContext(ctx, query, sessionID)
	if err != nil {
		return fmt.Errorf("failed to delete context: %w", err)
	}

	return nil
}
