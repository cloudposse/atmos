package tui

import (
	"cmp"
	"context"
	"slices"

	"github.com/cloudposse/atmos/pkg/ai/session"
	aiTypes "github.com/cloudposse/atmos/pkg/ai/types"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// compactedHistory is the part of a session's conversation that auto-compact archived.
type compactedHistory struct {
	combined []*session.Message // The summaries and the remaining messages, in stored order.
	archived map[int64]bool     // The storage IDs of the messages that the summaries replace.
}

// autoCompactEnabled reports whether auto-compact applies to this chat: a persisted session
// with ai.sessions.auto_compact.enabled set. It does not apply while the chat uses another
// provider because the session's is not available: that provider does not get the earlier
// messages, so it must not get or write a summary of them either.
func (m *ChatModel) autoCompactEnabled() bool {
	return m.manager != nil && m.sess != nil && m.atmosConfig != nil &&
		m.atmosConfig.AI.Sessions.AutoCompact.Enabled && !m.usesFallbackProvider()
}

// runAutoCompact compacts the session's stored history when it reached the trigger threshold,
// as `atmos ai ask` and `atmos ai exec` do with --session. It returns the session's summaries
// and the storage IDs of the archived messages they replace. The compaction progress is shown
// through the session manager's status callback.
//
// Archived messages are identified by storage ID, not by position or text: messages are saved
// asynchronously, so storage order can differ from the chat's order, a message whose save
// failed is not stored at all, and two messages can have the same text. Every stored message
// is read before compaction runs; a stored message that is no longer active afterwards is
// archived. A message saved in between is never counted as archived, and a message that never
// reached storage is always sent. When the session cannot be read completely, including after
// a compaction whose reload failed, compaction is skipped for the turn and the full in-memory
// history is sent.
//
// The conversation's messages that are still being saved are waited for first: a message that is
// stored, and can be compacted, before its storage ID is known would be sent with its summary.
func (m *ChatModel) runAutoCompact(ctx context.Context, conversation []ChatMessage) compactedHistory {
	if !m.autoCompactEnabled() {
		return compactedHistory{}
	}
	waitForSaves(ctx, conversation)

	stored, err := m.manager.GetMessages(ctx, m.sess.ID, 0)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return compactedHistory{}
	}
	combined, err := m.manager.GetMessagesWithCompaction(ctx, m.sess.ID, 0)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return compactedHistory{}
	}
	return newCompactedHistory(stored, combined)
}

// newCompactedHistory compares the stored messages of a session with its conversation after
// compaction, which has summaries in place of the messages they replace.
func newCompactedHistory(stored, combined []*session.Message) compactedHistory {
	compacted := compactedHistory{combined: combined, archived: make(map[int64]bool)}
	sent := make(map[int64]bool, len(combined))
	for _, msg := range combined {
		if !msg.IsSummary {
			sent[msg.ID] = true
		}
	}
	for _, msg := range stored {
		if !sent[msg.ID] {
			compacted.archived[msg.ID] = true
		}
	}
	return compacted
}

// merge adds the summaries to history, the last messages of the conversation that are sent to
// provider as they are. Each summary takes the place of the first message it replaces in the
// chat, so messages that are not stored keep their place too, also when messages are stored in
// another order than the chat's. Summaries are always sent, also when the history limits dropped
// the messages around them.
func (c *compactedHistory) merge(conversation []ChatMessage, provider string, history []aiTypes.Message) []aiTypes.Message {
	dropped := len(filterMessages(conversation, provider, c.archived)) - len(history)
	summaries := placeSummaries(conversation, c.combined)
	merged := make([]aiTypes.Message, 0, len(summaries)+len(history)+1)
	next := 0
	for _, placed := range summaries {
		before := conversation[:placed.at]
		end := max(len(filterMessages(before, provider, c.archived))-dropped, next)
		merged = append(merged, history[next:end]...)
		merged = append(merged, aiTypes.Message{Role: aiTypes.RoleUser, Content: placed.content})
		next = end
	}
	return append(merged, history[next:]...)
}

// placedSummary is a summary with its place in the chat.
type placedSummary struct {
	at      int // The index of the first message in the chat that the summary replaces.
	content string
}

// placeSummaries returns the summaries of combined, the conversation in stored order, in the order
// of their places in the chat. A summary that replaces no message in the chat, because another
// process added and compacted them, stays after the message or summary that precedes it in combined.
func placeSummaries(conversation []ChatMessage, combined []*session.Message) []placedSummary {
	positions := chatPositions(conversation)
	var placed []placedSummary
	next := 0 // The place after the last message of combined that the chat has.
	for _, msg := range combined {
		if !msg.IsSummary {
			if at, ok := positions[msg.ID]; ok {
				next = at + 1
			}
			continue
		}
		if at := firstSummarized(positions, msg); at >= 0 {
			next = at
		}
		placed = append(placed, placedSummary{at: next, content: msg.Content})
	}
	slices.SortStableFunc(placed, func(a, b placedSummary) int { return cmp.Compare(a.at, b.at) })
	return placed
}

// chatPositions returns the index in conversation of each message that is stored, by storage ID.
func chatPositions(conversation []ChatMessage) map[int64]int {
	positions := make(map[int64]int, len(conversation))
	for i := range conversation {
		if id := conversation[i].save.storageID(); id != 0 {
			positions[id] = i
		}
	}
	return positions
}

// firstSummarized returns the first position in the chat of a message that summary replaces, or -1
// when the chat has none of them.
func firstSummarized(positions map[int64]int, summary *session.Message) int {
	first := -1
	for _, id := range summary.Summarizes {
		if at, ok := positions[id]; ok && (first < 0 || at < first) {
			first = at
		}
	}
	return first
}
