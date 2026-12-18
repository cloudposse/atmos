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
// as assistant messages and how many of the oldest conversation messages they replace. The
// compaction progress is shown through the session manager's status callback.
func (m *ChatModel) runAutoCompact(ctx context.Context) ([]aiTypes.Message, int) {
	if !m.autoCompactEnabled() {
		return nil, 0
	}

	// Count the stored messages before loading the compacted history. Messages are saved
	// asynchronously, and compaction only archives messages that exist when it runs: a message
	// saved between the two reads then lowers the archived count below, so at worst an
	// already-summarized message is also sent. Counting afterwards would raise it instead and
	// drop a message that no summary covers.
	total, err := m.manager.GetMessageCount(ctx, m.sess.ID)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return nil, 0
	}
	combined, err := m.manager.GetMessagesWithCompaction(ctx, m.sess.ID, 0)
	if err != nil {
		log.Debugf("Auto-compact skipped: %v", err)
		return nil, 0
	}

	var summaries []aiTypes.Message
	active := 0
	for _, msg := range combined {
		if msg.IsSummary {
			summaries = append(summaries, aiTypes.Message{Role: aiTypes.RoleAssistant, Content: msg.Content})
			continue
		}
		active++
	}

	// Stored messages that are neither active nor returned are archived into the summaries.
	return summaries, max(total-active, 0)
}
