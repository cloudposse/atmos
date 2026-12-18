package tui

import (
	"context"

	aiTypes "github.com/cloudposse/atmos/pkg/ai/types"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// autoCompactEnabled reports whether auto-compact applies to this chat: a persisted session
// with ai.sessions.auto_compact.enabled set.
func (m *ChatModel) autoCompactEnabled() bool {
	return m.manager != nil && m.sess != nil && m.atmosConfig != nil &&
		m.atmosConfig.AI.Sessions.AutoCompact.Enabled
}

// runAutoCompact compacts the session's stored history when it reached the trigger threshold,
// as `atmos ai ask` and `atmos ai exec` do with --session. It returns the session's summaries
// as user messages and the storage IDs of the archived messages they replace. The
// compaction progress is shown through the session manager's status callback.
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
func (m *ChatModel) runAutoCompact(ctx context.Context, conversation []ChatMessage) ([]aiTypes.Message, map[int64]bool) {
	if !m.autoCompactEnabled() {
		return nil, nil
	}
	waitForSaves(ctx, conversation)

	stored, err := m.manager.GetMessages(ctx, m.sess.ID, 0)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return nil, nil
	}
	combined, err := m.manager.GetMessagesWithCompaction(ctx, m.sess.ID, 0)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return nil, nil
	}

	var summaries []aiTypes.Message
	active := make(map[int64]bool, len(combined))
	for _, msg := range combined {
		if msg.IsSummary {
			summaries = append(summaries, aiTypes.Message{Role: aiTypes.RoleUser, Content: msg.Content})
			continue
		}
		active[msg.ID] = true
	}

	archived := make(map[int64]bool)
	for _, msg := range stored {
		if !active[msg.ID] {
			archived[msg.ID] = true
		}
	}
	return summaries, archived
}
