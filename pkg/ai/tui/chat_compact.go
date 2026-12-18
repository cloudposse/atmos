package tui

import (
	"context"

	"github.com/cloudposse/atmos/pkg/ai/session"
	aiTypes "github.com/cloudposse/atmos/pkg/ai/types"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// compactedHistory is the part of a session's conversation that auto-compact archived.
type compactedHistory struct {
	summaries []aiTypes.Message // The summaries, in conversation order.
	summaryAt []int             // The place of each summary in the session's conversation.
	sentAt    map[int64]int     // The places of the stored messages that are sent as they are, by storage ID.
	archived  map[int64]bool    // The storage IDs of the messages that the summaries replace.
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
// as user messages, their places in the conversation, and the storage IDs of the archived
// messages they replace. The compaction progress is shown through the session manager's status
// callback.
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
	compacted := compactedHistory{sentAt: make(map[int64]int, len(combined)), archived: make(map[int64]bool)}
	for i, msg := range combined {
		if msg.IsSummary {
			compacted.summaries = append(compacted.summaries, aiTypes.Message{Role: aiTypes.RoleUser, Content: msg.Content})
			compacted.summaryAt = append(compacted.summaryAt, i)
			continue
		}
		compacted.sentAt[msg.ID] = i
	}
	for _, msg := range stored {
		if _, sent := compacted.sentAt[msg.ID]; !sent {
			compacted.archived[msg.ID] = true
		}
	}
	return compacted
}

// merge adds the summaries to history, which holds the last messages of retained, the chat
// messages sent as they are. Each summary goes after the retained messages that come before it in
// the session's conversation. Summaries are always sent, also when the history limits dropped
// the messages around them.
func (c *compactedHistory) merge(retained []ChatMessage, history []aiTypes.Message) []aiTypes.Message {
	dropped := len(retained) - len(history)
	merged := make([]aiTypes.Message, 0, len(c.summaries)+len(history)+1)
	next := 0
	for i, summary := range c.summaries {
		end := max(c.countBefore(retained, c.summaryAt[i])-dropped, next)
		merged = append(merged, history[next:end]...)
		merged = append(merged, summary)
		next = end
	}
	return append(merged, history[next:]...)
}

// countBefore returns how many of the retained messages precede place in the session's
// conversation: all up to the last one stored before it. Messages that are not stored keep their
// place in the chat.
func (c *compactedHistory) countBefore(retained []ChatMessage, place int) int {
	for i := len(retained) - 1; i >= 0; i-- {
		if at, stored := c.sentAt[retained[i].save.storageID()]; stored && at < place {
			return i + 1
		}
	}
	return 0
}
