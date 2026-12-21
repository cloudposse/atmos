package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	// DefaultMaxSessions is the default maximum number of sessions to keep.
	DefaultMaxSessions = 40
	// DefaultRetentionDays is the default number of days to retain sessions.
	DefaultRetentionDays = 30
	// RetentionUnset signals that the caller did not explicitly request a
	// retention period, so CleanOldSessions falls back to DefaultRetentionDays.
	// This is distinct from an explicit retentionDays of 0, which now means
	// "delete all sessions immediately" (no positive retention window) —
	// a plain int can't otherwise tell "unset" and "explicitly zero" apart.
	RetentionUnset = -1
)

// Manager handles session lifecycle and operations.
type Manager struct {
	storage         Storage
	projectPath     string
	maxSessions     int
	compactor       Compactor
	atmosConfig     *schema.AtmosConfiguration
	compactCallback CompactStatusCallback
}

// NewManager creates a new session manager.
func NewManager(storage Storage, projectPath string, maxSessions int, atmosConfig *schema.AtmosConfiguration) *Manager {
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}

	// Create compactor.
	compactor := NewCompactor(storage, atmosConfig)

	return &Manager{
		storage:         storage,
		projectPath:     projectPath,
		maxSessions:     maxSessions,
		compactor:       compactor,
		atmosConfig:     atmosConfig,
		compactCallback: nil,
	}
}

// SetCompactStatusCallback sets the callback for compaction status updates.
// This allows UI components to be notified when compaction starts/completes.
func (m *Manager) SetCompactStatusCallback(callback CompactStatusCallback) {
	m.compactCallback = callback
}

// CreateSession creates a new session.
func (m *Manager) CreateSession(ctx context.Context, params CreateSessionParams) (*Session, error) {
	// Generate unique ID.
	id := uuid.New().String()

	name := params.Name
	// If no name provided, generate timestamp-based name.
	if name == "" {
		name = fmt.Sprintf("session-%s", time.Now().Format("20060102-150405"))
	}

	session := &Session{
		ID:          id,
		Name:        name,
		ProjectPath: m.projectPath,
		Model:       params.Model,
		Provider:    params.Provider,
		Skill:       params.Skill,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		Metadata:    params.Metadata,
	}

	if err := m.storage.CreateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	return session, nil
}

// GetSession retrieves a session by ID.
func (m *Manager) GetSession(ctx context.Context, id string) (*Session, error) {
	session, err := m.storage.GetSession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get session: %w", err)
	}

	return session, nil
}

// GetSessionByName retrieves a session by name within the current project.
func (m *Manager) GetSessionByName(ctx context.Context, name string) (*Session, error) {
	session, err := m.storage.GetSessionByName(ctx, m.projectPath, name)
	if err != nil {
		return nil, fmt.Errorf("failed to get session by name: %w", err)
	}

	return session, nil
}

// ListSessions returns all sessions for the current project.
func (m *Manager) ListSessions(ctx context.Context) ([]*Session, error) {
	sessions, err := m.storage.ListSessions(ctx, m.projectPath, m.maxSessions)
	if err != nil {
		return nil, fmt.Errorf("failed to list sessions: %w", err)
	}

	return sessions, nil
}

// AddMessage adds a message exchanged with the session's provider to a session.
func (m *Manager) AddMessage(ctx context.Context, sessionID, role, content string) error {
	return m.SaveMessage(ctx, &Message{SessionID: sessionID, Role: role, Content: content})
}

// SaveMessage adds a message to its session and sets its storage ID. A message without a creation
// time gets the current one, and one without a provider belongs to the provider the session has now.
// Messages are read in the order of their creation times: set them when messages are saved
// concurrently.
func (m *Manager) SaveMessage(ctx context.Context, message *Message) error {
	defer perf.Track(m.atmosConfig, "session.Manager.SaveMessage")()

	// Verify session exists.
	session, err := m.storage.GetSession(ctx, message.SessionID)
	if err != nil {
		return errUtils.ErrAISessionNotFound
	}

	message.Provider = messageProvider(message.Role, message.Provider, session)
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now()
	}
	if err := m.storage.AddMessage(ctx, message); err != nil {
		return fmt.Errorf("failed to add message: %w", err)
	}

	// Update session timestamp.
	session, err = m.storage.GetSession(ctx, message.SessionID)
	if err == nil && session != nil {
		session.UpdatedAt = time.Now()
		_ = m.storage.UpdateSession(ctx, session)
	}

	return nil
}

// messageProvider returns the provider to store with a message of session: its own one, or the
// session's when it has none. System messages are not exchanged with a provider.
func messageProvider(role, provider string, session *Session) string {
	if provider != "" || role == RoleSystem || session == nil {
		return provider
	}
	return session.Provider
}

// GetMessages retrieves messages for a session.
func (m *Manager) GetMessages(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	messages, err := m.storage.GetMessages(ctx, sessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to get messages: %w", err)
	}

	return messages, nil
}

// GetMessagesWithCompaction retrieves messages for a session with auto-compact support.
func (m *Manager) GetMessagesWithCompaction(ctx context.Context, sessionID string, limit int) ([]*Message, error) {
	compactConfig := m.getCompactConfig()

	// Load active (non-archived) messages.
	activeMessages, err := m.storage.GetActiveMessages(ctx, sessionID, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to get active messages: %w", err)
	}

	// Load summaries.
	summaries, err := m.storage.GetSummaries(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to get summaries: %w", err)
	}

	// Run compaction if needed and reload data.
	activeMessages, summaries, err = m.runCompactionIfNeeded(ctx, sessionID, activeMessages, summaries, compactConfig)
	if err != nil {
		return nil, err
	}

	// Load all messages, for their order and for the archived ones. They are read last, so they
	// include every active message and every message that a summary replaces, also those that
	// another process saved or compacted in the meantime.
	storedMessages, err := m.storage.GetMessages(ctx, sessionID, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to get messages: %w", err)
	}

	// Combine summaries and active messages. Archived messages without a usable summary are
	// kept as they are.
	summaries = usableSummaries(summaries, activeMessages)
	uncovered := uncoveredMessages(storedMessages, activeMessages, summaries)
	combinedMessages := combineConversation(storedMessages, summaryMessages(summaries, compactConfig), uncovered, activeMessages)

	// Apply limit if specified.
	if limit > 0 && len(combinedMessages) > limit {
		combinedMessages = combinedMessages[len(combinedMessages)-limit:]
	}

	return combinedMessages, nil
}

// runCompactionIfNeeded checks if compaction is needed and performs it, returning updated messages and summaries.
//
// A failed compaction keeps the messages as they were. After a successful one, the compacted
// messages are archived and only their new summary carries them, so the messages and the
// summaries are both reloaded and a failed reload is returned as an error: the new active
// messages with the old summaries would silently drop the compacted conversation, and the old
// active messages with the new summaries would send it twice.
func (m *Manager) runCompactionIfNeeded(ctx context.Context, sessionID string, activeMessages []*Message, summaries []*Summary, config *CompactConfig) ([]*Message, []*Summary, error) {
	maxMessages := m.getMaxMessages()
	shouldCompact, plan := m.compactor.ShouldCompact(activeMessages, maxMessages, config)
	if !shouldCompact {
		return activeMessages, summaries, nil
	}

	plan.SessionID = sessionID
	m.notifyCompactStatus("starting", len(plan.MessagesToCompact), plan.EstimatedSavings, nil)

	result, err := m.compactor.Compact(ctx, plan, config)
	switch {
	case errors.Is(err, errUtils.ErrAICompactConflict):
		// Another process compacted this session first: nothing was written here, and the
		// reload below picks up its result.
		m.notifyCompactStatus("failed", len(plan.MessagesToCompact), 0, err)
	case err != nil:
		m.notifyCompactStatus("failed", len(plan.MessagesToCompact), 0, err)
		ui.Warningf("auto-compact failed: %v", err)
		return activeMessages, summaries, nil
	default:
		m.notifyCompactStatus("completed", len(plan.MessagesToCompact), result.TokenCount, nil)
	}

	// Reload data after compaction. The messages are read before the summaries, so a
	// compaction committed in between leaves its messages active and its summary unused.
	reloadedMessages, err := m.storage.GetActiveMessages(ctx, sessionID, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to reload active messages after compaction: %w", err)
	}
	reloadedSummaries, err := m.storage.GetSummaries(ctx, sessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to reload summaries after compaction: %w", err)
	}

	return reloadedMessages, reloadedSummaries, nil
}

// notifyCompactStatus sends a compaction status update if a callback is registered.
func (m *Manager) notifyCompactStatus(stage string, messageCount, estimatedSavings int, err error) {
	if m.compactCallback == nil {
		return
	}
	m.compactCallback(CompactStatus{
		Stage:            stage,
		MessageCount:     messageCount,
		EstimatedSavings: estimatedSavings,
		Error:            err,
	})
}

// usableSummaries returns the summaries a conversation is built from, in their stored order.
//
// Earlier versions stored a summary and then archived the messages it replaces, in two writes.
// When the second write failed (a database error, or a cancellation between them), the summary
// stayed stored while its messages were still active, and a later compaction could summarize
// the same messages again. A compaction committed by another process between reading the
// messages and reading the summaries looks the same. Using every stored summary would send
// that part of the conversation twice. A summary is therefore used only when none of its
// messages is still active (the active messages carry that conversation), and only when no
// newer usable summary already covers any of its messages. The archived messages that then have
// no summary are sent as they are (see uncoveredMessages). This holds for any partial state,
// including sessions stored before.
func usableSummaries(summaries []*Summary, activeMessages []*Message) []*Summary {
	if len(summaries) == 0 {
		return summaries
	}
	active := messageIDSet(activeMessages)

	keep := make([]bool, len(summaries))
	covered := make(map[int64]bool)
	for _, i := range newestFirst(summaries) {
		ids := summaries[i].OriginalMessageIDs
		if anyMessageIn(ids, active) || anyMessageIn(ids, covered) {
			continue
		}
		keep[i] = true
		for _, id := range ids {
			covered[id] = true
		}
	}
	return keptSummaries(summaries, keep)
}

// uncoveredMessages returns the archived messages that no summary covers, in their stored order:
// the stored messages that are neither active nor in a summary. Overlapping compactions of
// earlier versions leave such messages when only one of their summaries is used.
func uncoveredMessages(stored, active []*Message, summaries []*Summary) []*Message {
	carried := messageIDSet(active)
	for _, summary := range summaries {
		for _, id := range summary.OriginalMessageIDs {
			carried[id] = true
		}
	}
	var uncovered []*Message
	for _, msg := range stored {
		if !carried[msg.ID] {
			uncovered = append(uncovered, msg)
		}
	}
	return uncovered
}

// messageIDSet returns the IDs of messages as a set.
func messageIDSet(messages []*Message) map[int64]bool {
	set := make(map[int64]bool, len(messages))
	for _, msg := range messages {
		set[msg.ID] = true
	}
	return set
}

// newestFirst returns the indexes of summaries ordered newest first, so a summary written again
// for the same messages wins over the older one. Summaries are stored oldest first, so of two
// with the same time the later one is newer.
func newestFirst(summaries []*Summary) []int {
	order := make([]int, len(summaries))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		ta, tb := summaries[order[a]].CompactedAt, summaries[order[b]].CompactedAt
		if ta.Equal(tb) {
			return order[a] > order[b]
		}
		return ta.After(tb)
	})
	return order
}

// keptSummaries returns the summaries whose keep flag is set, in their stored order.
func keptSummaries(summaries []*Summary, keep []bool) []*Summary {
	kept := make([]*Summary, 0, len(summaries))
	for i, summary := range summaries {
		if keep[i] {
			kept = append(kept, summary)
		}
	}
	return kept
}

// anyMessageIn reports whether any of ids is in set.
func anyMessageIn(ids []int64, set map[int64]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}

// summaryMessages returns the summaries as labeled user messages. A summary is a user message,
// because Anthropic models reject a conversation that starts with an assistant message.
func summaryMessages(summaries []*Summary, config *CompactConfig) []*Message {
	messages := make([]*Message, 0, len(summaries))
	for _, summary := range summaries {
		content := summary.SummaryContent

		// Add markers if configured.
		if config.ShowSummaryMarkers {
			content = fmt.Sprintf("[SUMMARY: %s]\n\n%s\n\n[END SUMMARY]",
				summary.MessageRange, summary.SummaryContent)
		} else if !strings.HasPrefix(content, summaryHeader) {
			content = summaryHeader + content
		}

		messages = append(messages, &Message{
			ID:         -1, // Negative ID to indicate it's a summary.
			SessionID:  summary.SessionID,
			Role:       RoleUser,
			Content:    content,
			CreatedAt:  summary.CompactedAt,
			Archived:   false,
			IsSummary:  true,
			Summarizes: summary.OriginalMessageIDs,
		})
	}
	return messages
}

// combineConversation combines summary messages, archived messages without a summary, and active
// messages in conversation order: each one is placed by its position in stored, the stored
// messages in conversation order, and a summary by the first message it replaces. Messages that
// are not in stored, and summaries of only such messages, come last.
//
// Summaries cannot be ordered by time, because a summary is written after the recent messages
// that the compaction kept, nor by message ID, because messages saved at the same time can get
// their IDs in another order. An active message can come before a summary when it was saved
// after later messages were already compacted.
func combineConversation(stored, summaries, uncovered, active []*Message) []*Message {
	storedAt := make(map[int64]int, len(stored))
	for i, msg := range stored {
		storedAt[msg.ID] = i
	}
	position := func(msg *Message) int {
		if msg.IsSummary {
			return firstPosition(msg.Summarizes, storedAt, len(stored))
		}
		if at, ok := storedAt[msg.ID]; ok {
			return at
		}
		return len(stored)
	}

	combined := slices.Concat(summaries, uncovered, active)
	slices.SortStableFunc(combined, func(a, b *Message) int {
		return cmp.Compare(position(a), position(b))
	})
	return combined
}

// firstPosition returns the first place of any of ids in storedAt, or end when none is stored.
func firstPosition(ids []int64, storedAt map[int64]int, end int) int {
	first := end
	for _, id := range ids {
		if at, ok := storedAt[id]; ok {
			first = min(first, at)
		}
	}
	return first
}

// getCompactConfig returns the auto-compact configuration.
func (m *Manager) getCompactConfig() *CompactConfig {
	if m.atmosConfig == nil || !m.atmosConfig.AI.Sessions.AutoCompact.Enabled {
		cfg := DefaultCompactConfig()
		return &cfg
	}

	config := m.atmosConfig.AI.Sessions.AutoCompact

	// Convert schema config to session config.
	return &CompactConfig{
		Enabled:            config.Enabled,
		TriggerThreshold:   getOrDefault(config.TriggerThreshold, defaultTriggerThreshold),
		CompactRatio:       getOrDefault(config.CompactRatio, defaultCompactRatio),
		PreserveRecent:     getOrDefaultInt(config.PreserveRecent, defaultMinMessages),
		UseAISummary:       config.UseAISummary, // Off unless atmos.yaml enables it.
		ShowSummaryMarkers: config.ShowSummaryMarkers,
	}
}

// getMaxMessages returns the configured max messages limit.
func (m *Manager) getMaxMessages() int {
	if m.atmosConfig == nil {
		return 0 // Unlimited
	}

	return m.atmosConfig.AI.MaxHistoryMessages
}

// Helper functions for config defaults.
func getOrDefault(value float64, defaultValue float64) float64 {
	if value == 0 {
		return defaultValue
	}
	return value
}

func getOrDefaultInt(value int, defaultValue int) int {
	if value == 0 {
		return defaultValue
	}
	return value
}

// GetMessageCount returns the number of messages in a session.
func (m *Manager) GetMessageCount(ctx context.Context, sessionID string) (int, error) {
	count, err := m.storage.GetMessageCount(ctx, sessionID)
	if err != nil {
		return 0, fmt.Errorf("failed to get message count: %w", err)
	}

	return count, nil
}

// AddContext adds a context item to a session.
func (m *Manager) AddContext(ctx context.Context, sessionID, contextType, key, value string) error {
	item := &ContextItem{
		SessionID:    sessionID,
		ContextType:  contextType,
		ContextKey:   key,
		ContextValue: value,
	}

	if err := m.storage.AddContext(ctx, item); err != nil {
		return fmt.Errorf("failed to add context: %w", err)
	}

	return nil
}

// GetContext retrieves all context items for a session.
func (m *Manager) GetContext(ctx context.Context, sessionID string) ([]*ContextItem, error) {
	items, err := m.storage.GetContext(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to get context: %w", err)
	}

	return items, nil
}

// UpdateSession updates an existing session.
func (m *Manager) UpdateSession(ctx context.Context, sess *Session) error {
	if err := m.storage.UpdateSession(ctx, sess); err != nil {
		return fmt.Errorf("failed to update session: %w", err)
	}

	return nil
}

// DeleteSession deletes a session and all its data.
func (m *Manager) DeleteSession(ctx context.Context, id string) error {
	// Delete context first.
	_ = m.storage.DeleteContext(ctx, id)

	// Delete session.
	if err := m.storage.DeleteSession(ctx, id); err != nil {
		return fmt.Errorf("failed to delete session: %w", err)
	}

	return nil
}

// CleanOldSessions removes sessions older than the specified duration.
// A negative retentionDays (see RetentionUnset) means "not specified" and
// falls back to DefaultRetentionDays. A retentionDays value of 0 is honored
// literally: the cutoff is "now", so every existing session is deleted.
func (m *Manager) CleanOldSessions(ctx context.Context, retentionDays int) (int, error) {
	if retentionDays < 0 {
		retentionDays = DefaultRetentionDays
	}

	cutoff := time.Now().AddDate(0, 0, -retentionDays)

	count, err := m.storage.DeleteOldSessions(ctx, cutoff)
	if err != nil {
		return 0, fmt.Errorf("failed to clean old sessions: %w", err)
	}

	return count, nil
}

// Close closes the storage backend.
func (m *Manager) Close() error {
	return m.storage.Close()
}
