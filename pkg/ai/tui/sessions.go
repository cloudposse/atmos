package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/session"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	doubleNewline          = "\n\n"
	filterAll              = "all"
	sessionNamePlaceholder = "Enter new session name"
)

// sessionListLoadedMsg is sent when the session list has been loaded.
type sessionListLoadedMsg struct {
	sessions []*session.Session
	err      error
}

// sessionSwitchedMsg is sent when a session switch is complete.
type sessionSwitchedMsg struct {
	session  *session.Session
	messages []*session.Message
	client   ai.Client // The client for the session's provider, or nil to keep the current one.
	current  string    // The chat's provider when the switch started.
	err      error
}

// sessionDeletedMsg is sent when a session has been deleted.
type sessionDeletedMsg struct {
	sessionID string
	err       error
}

// sessionRenamedMsg is sent when a session has been renamed.
type sessionRenamedMsg struct {
	sessionID string
	newName   string
	err       error
}

// sessionListStyles holds the styles for the session list view.
type sessionListStyles struct {
	title    lipgloss.Style
	help     lipgloss.Style
	session  lipgloss.Style
	selected lipgloss.Style
	error    lipgloss.Style
	warning  lipgloss.Style
}

// handleSessionListLoaded processes the session list loaded message.
func (m *ChatModel) handleSessionListLoaded(msg sessionListLoadedMsg) {
	if msg.err != nil {
		m.sessionListError = msg.err.Error()
	} else {
		m.availableSessions = msg.sessions
		m.selectedSessionIndex = 0
		m.sessionListError = ""
		m.currentView = viewModeSessionList
		// Initialize filter to "all" if not set
		if m.sessionFilter == "" {
			m.sessionFilter = filterAll
		}
	}
}

// restoreSkillFromSession restores the skill associated with a session.
func (m *ChatModel) restoreSkillFromSession(sess *session.Session) {
	if sess == nil || sess.Skill == "" || m.skillRegistry == nil {
		return
	}

	skill, err := m.skillRegistry.Get(sess.Skill)
	if err != nil {
		log.Debugf("Skill %q from session not found, using current skill", sess.Skill)
		return
	}

	systemPrompt, promptErr := skill.LoadSystemPrompt()
	if promptErr != nil {
		log.Debugf("Failed to load system prompt for skill %q: %v, using default", skill.Name, promptErr)
	} else {
		skill.SystemPrompt = systemPrompt
	}

	m.currentSkill = skill
}

// convertSessionMessages converts session messages to chat messages.
func (m *ChatModel) convertSessionMessages(messages []*session.Message, sessionProvider string) {
	for _, sessionMsg := range messages {
		// Tag user and assistant messages with the session's provider, as addMessage does.
		provider := ""
		if sessionMsg.Role != roleSystem {
			provider = sessionProvider
		}

		m.messages = append(m.messages, ChatMessage{
			Role:     sessionMsg.Role,
			Content:  sessionMsg.Content,
			Time:     sessionMsg.CreatedAt,
			Provider: provider,
			save:     savedMessage(sessionMsg.ID),
		})
	}
}

// switchRepeatedMsg is the result of a session switch that was repeated (see needsSessionClient).
type switchRepeatedMsg struct {
	result sessionSwitchedMsg
}

// handleTransition applies the result of a background command that changes the chat's session or
// client. A result that arrives during a turn is applied when the turn ends: the turn's requests,
// its compaction and its response belong to the session and the provider it started with.
func (m *ChatModel) handleTransition(msg tea.Msg) tea.Cmd {
	if _, repeated := msg.(switchRepeatedMsg); repeated {
		// The changes that are waiting arrived after the one that was repeated.
		m.transitions = append([]tea.Msg{msg}, m.transitions...)
	} else {
		m.transitions = append(m.transitions, msg)
	}
	if m.isLoading {
		return nil
	}
	return m.applyPendingTransitions()
}

// applyPendingTransitions applies the waiting session and provider changes in the order they
// arrived. When a session switch has to be repeated, the changes after it wait for its result,
// so the last change still wins.
func (m *ChatModel) applyPendingTransitions() tea.Cmd {
	var cmds []tea.Cmd
	for len(m.transitions) > 0 {
		next := m.transitions[0]
		if repeated, ok := next.(switchRepeatedMsg); ok {
			m.repeatingSwitch = false
			next = repeated.result
		}
		if m.repeatingSwitch {
			break
		}
		m.transitions = m.transitions[1:]
		if cmd := m.applyTransition(next); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// applyTransition applies one session or provider change.
func (m *ChatModel) applyTransition(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case sessionSwitchedMsg:
		return m.handleSessionSwitched(&msg)
	case sessionCreatedMsg:
		return m.handleSessionCreated(msg)
	case sessionDeletedMsg:
		return m.handleSessionDeleted(msg)
	case providerSwitchedMsg:
		m.handleProviderSwitched(msg)
	}
	return nil
}

// repeatSwitch switches to sess again, with a client for its provider.
func (m *ChatModel) repeatSwitch(sess *session.Session) tea.Cmd {
	m.repeatingSwitch = true
	switchSession := m.switchSession(sess)
	return func() tea.Msg {
		result, _ := switchSession().(sessionSwitchedMsg)
		return switchRepeatedMsg{result: result}
	}
}

// needsSessionClient reports whether a change to sess has to be repeated to get a client for its
// provider: the change kept the chat's client, because the chat used the session's provider when
// the change started, but another change that was applied since replaced that client.
func (m *ChatModel) needsSessionClient(sess *session.Session, client ai.Client, current string) bool {
	return client == nil && sess != nil && sess.Provider != "" &&
		sess.Provider == current && sess.Provider != m.getCurrentProvider()
}

// handleSessionSwitched processes the session switched message.
func (m *ChatModel) handleSessionSwitched(msg *sessionSwitchedMsg) tea.Cmd {
	if msg.err != nil {
		m.sessionListError = msg.err.Error()
		return nil
	}
	if m.needsSessionClient(msg.session, msg.client, msg.current) {
		return m.repeatSwitch(msg.session)
	}

	if msg.client != nil {
		m.useClient(msg.client, msg.session.Provider)
	}
	m.sess = msg.session
	m.messages = make([]ChatMessage, 0)

	m.restoreSkillFromSession(msg.session)

	sessionProvider := ""
	if msg.session != nil {
		sessionProvider = msg.session.Provider
	}

	m.convertSessionMessages(msg.messages, sessionProvider)
	m.notifyProviderMismatch()
	m.updateViewportContent()
	m.currentView = viewModeChat
	m.textarea.Focus()
	m.sessionListError = ""
	return nil
}

// sessionListView renders the session list interface.
func (m *ChatModel) sessionListView() string {
	styles := m.sessionListStyles()
	var content strings.Builder

	m.renderSessionListHeader(&content, &styles)
	m.renderSessionListDialogs(&content, &styles)
	m.renderSessionListContent(&content, &styles)

	return content.String()
}

// renderSessionListHeader renders the title and help text.
func (m *ChatModel) renderSessionListHeader(content *strings.Builder, styles *sessionListStyles) {
	// Title with filter indicator
	title := "Session List"
	if m.sessionFilter != filterAll {
		filterName := m.getFilterDisplayName(m.sessionFilter)
		title = fmt.Sprintf("Session List [%s]", filterName)
	}
	content.WriteString(styles.title.Render(title))
	content.WriteString(newlineChar)

	// Show different help text based on state
	switch {
	case m.deleteConfirm:
		content.WriteString(styles.help.Render("y: Confirm Delete | n/Esc: Cancel"))
	case m.renameMode:
		content.WriteString(styles.help.Render("Enter: Save | Esc: Cancel"))
	default:
		content.WriteString(styles.help.Render("↑/↓: Navigate | Enter: Select | d: Delete | r: Rename | f: Filter | n/Ctrl+N: New | Esc/q: Back | Ctrl+C: Quit"))
	}
	content.WriteString(doubleNewline)

	if m.sessionListError != "" {
		content.WriteString(styles.error.Render(fmt.Sprintf("Error: %s", m.sessionListError)))
		content.WriteString(doubleNewline)
	}
}

// renderSessionListDialogs renders any active dialogs.
func (m *ChatModel) renderSessionListDialogs(content *strings.Builder, styles *sessionListStyles) {
	// Show delete confirmation if active
	if m.deleteConfirm && m.deleteSessionID != "" {
		m.renderDeleteConfirmation(content, styles)
		content.WriteString(doubleNewline)
	}

	// Show rename dialog if active
	if m.renameMode && m.renameSessionID != "" {
		m.renderRenameDialog(content, styles)
		content.WriteString(doubleNewline)
	}
}

// renderSessionListContent renders the session list or empty state.
func (m *ChatModel) renderSessionListContent(content *strings.Builder, styles *sessionListStyles) {
	filteredSessions := m.filterSessions(m.availableSessions)

	if len(filteredSessions) == 0 {
		if m.sessionFilter != filterAll {
			content.WriteString(styles.session.Render(fmt.Sprintf("No sessions for %s", m.getFilterDisplayName(m.sessionFilter))))
		} else {
			content.WriteString(styles.session.Render("No sessions available"))
		}
	} else {
		m.renderFilteredSessionList(content, styles, filteredSessions)
	}
}

// sessionListStyles creates the styles for the session list view.
func (m *ChatModel) sessionListStyles() sessionListStyles {
	return sessionListStyles{
		title: lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
			Bold(true).
			Padding(1, 2),
		help: lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
			Padding(0, 2),
		session: lipgloss.NewStyle().
			Padding(0, 2),
		selected: lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success)).
			Bold(true).
			Padding(0, 2),
		error: lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Error)).
			Padding(0, 2),
		warning: lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Warning)).
			Bold(true).
			Padding(0, 2),
	}
}

// renderSessionList renders the list of sessions.
func (m *ChatModel) renderSessionList(content *strings.Builder, styles *sessionListStyles) {
	for i, sess := range m.availableSessions {
		prefix := "  "
		style := styles.session
		if i == m.selectedSessionIndex {
			prefix = "→ "
			style = styles.selected
		}

		// Get provider badge and color
		providerBadge, providerColor := m.getProviderBadge(sess.Provider)

		msgCount := sess.MessageCount

		// Build session info with provider badge
		var sessionLine strings.Builder
		sessionLine.WriteString(prefix)
		sessionLine.WriteString(sess.Name)
		sessionLine.WriteString(" ")

		// Add provider badge with color
		badgeStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color(providerColor)).
			Bold(true)
		sessionLine.WriteString(badgeStyle.Render(providerBadge))

		// Add metadata
		fmt.Fprintf(&sessionLine, " • %s • %d msg",
			sess.CreatedAt.Format("2006-01-02 15:04"),
			msgCount)

		content.WriteString(style.Render(sessionLine.String()))
		content.WriteString("\n")
	}
}

// renderFilteredSessionList renders the filtered list of sessions.
func (m *ChatModel) renderFilteredSessionList(content *strings.Builder, styles *sessionListStyles, sessions []*session.Session) {
	for i, sess := range sessions {
		prefix := "  "
		style := styles.session
		if i == m.selectedSessionIndex {
			prefix = "→ "
			style = styles.selected
		}

		// Get provider badge and color
		providerBadge, providerColor := m.getProviderBadge(sess.Provider)

		msgCount := sess.MessageCount

		// Build session info with provider badge
		var sessionLine strings.Builder
		sessionLine.WriteString(prefix)
		sessionLine.WriteString(sess.Name)
		sessionLine.WriteString(" ")

		// Add provider badge with color
		badgeStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color(providerColor)).
			Bold(true)
		sessionLine.WriteString(badgeStyle.Render(providerBadge))

		// Add metadata
		fmt.Fprintf(&sessionLine, " • %s • %d msg",
			sess.CreatedAt.Format("2006-01-02 15:04"),
			msgCount)

		content.WriteString(style.Render(sessionLine.String()))
		content.WriteString("\n")
	}
}

// getProviderBadge returns the badge and color for a provider.
// Provider identity colors are a stable palette, independent of semantic status colors.
func (m *ChatModel) getProviderBadge(provider string) (string, string) {
	meta, ok := providerCatalog[provider]
	if !ok {
		return "[AI]", defaultBadgeColor
	}
	return "[" + meta.Label + "]", meta.BadgeColor
}

// filterSessions filters sessions by the current provider filter.
func (m *ChatModel) filterSessions(sessions []*session.Session) []*session.Session {
	if m.sessionFilter == filterAll {
		return sessions
	}

	filtered := make([]*session.Session, 0)
	for _, sess := range sessions {
		if sess.Provider == m.sessionFilter {
			filtered = append(filtered, sess)
		}
	}
	return filtered
}

// getFilterDisplayName returns the display name for a filter.
func (m *ChatModel) getFilterDisplayName(filter string) string {
	if filter == filterAll {
		return "All"
	}
	return providerMetaFor(filter).Label
}

// cycleFilter cycles to the next provider filter. The filters are derived from the
// registered and configured providers, plus the providers of the listed sessions.
func (m *ChatModel) cycleFilter() {
	filters := m.sessionFilters()
	m.selectedSessionIndex = 0
	for i, f := range filters {
		if f == m.sessionFilter {
			m.sessionFilter = filters[(i+1)%len(filters)]
			return
		}
	}
	// Default to "all" if current filter not found.
	m.sessionFilter = filterAll
}

// deleteSession deletes the specified session.
func (m *ChatModel) deleteSession(sessionID string) tea.Cmd {
	return func() tea.Msg {
		if m.manager == nil {
			return sessionDeletedMsg{
				sessionID: sessionID,
				err:       errUtils.ErrAISessionManagerNotAvailable,
			}
		}

		ctx := context.Background()
		if err := m.manager.DeleteSession(ctx, sessionID); err != nil {
			return sessionDeletedMsg{
				sessionID: sessionID,
				err:       err,
			}
		}

		return sessionDeletedMsg{
			sessionID: sessionID,
			err:       nil,
		}
	}
}

// handleSessionDeleted processes the session deleted message.
func (m *ChatModel) handleSessionDeleted(msg sessionDeletedMsg) tea.Cmd {
	if msg.err != nil {
		m.sessionListError = fmt.Sprintf("Failed to delete session: %v", msg.err)
		m.deleteConfirm = false
		m.deleteSessionID = ""
		return nil
	}

	// Session deleted successfully
	m.sessionListError = ""
	m.deleteConfirm = false
	m.deleteSessionID = ""

	// If we deleted the current session, clear it
	if m.sess != nil && m.sess.ID == msg.sessionID {
		m.sess = nil
		m.messages = make([]ChatMessage, 0)
		m.updateViewportContent()
	}

	// Reload the session list
	return m.loadSessionList()
}

// renderDeleteConfirmation renders the delete confirmation dialog.
func (m *ChatModel) renderDeleteConfirmation(content *strings.Builder, styles *sessionListStyles) {
	// Find the session name to display
	var sessionName string
	for _, sess := range m.availableSessions {
		if sess.ID == m.deleteSessionID {
			sessionName = sess.Name
			break
		}
	}

	if sessionName == "" {
		sessionName = "Unknown Session"
	}

	warning := fmt.Sprintf("⚠️  Delete session '%s'? This action cannot be undone.", sessionName)
	content.WriteString(styles.warning.Render(warning))
}

// renameSession renames the specified session.
func (m *ChatModel) renameSession(sessionID, newName string) tea.Cmd {
	return func() tea.Msg {
		if m.manager == nil {
			return sessionRenamedMsg{
				sessionID: sessionID,
				newName:   newName,
				err:       errUtils.ErrAISessionManagerNotAvailable,
			}
		}

		ctx := context.Background()
		sess, err := m.manager.GetSession(ctx, sessionID)
		if err != nil {
			return sessionRenamedMsg{
				sessionID: sessionID,
				newName:   newName,
				err:       err,
			}
		}

		// Update the session name
		sess.Name = newName
		if err := m.manager.UpdateSession(ctx, sess); err != nil {
			return sessionRenamedMsg{
				sessionID: sessionID,
				newName:   newName,
				err:       err,
			}
		}

		return sessionRenamedMsg{
			sessionID: sessionID,
			newName:   newName,
			err:       nil,
		}
	}
}

// handleSessionRenamed processes the session renamed message.
func (m *ChatModel) handleSessionRenamed(msg sessionRenamedMsg) tea.Cmd {
	if msg.err != nil {
		m.sessionListError = fmt.Sprintf("Failed to rename session: %v", msg.err)
		m.renameMode = false
		m.renameSessionID = ""
		return nil
	}

	// Session renamed successfully
	m.sessionListError = ""
	m.renameMode = false
	m.renameSessionID = ""

	// If we renamed the current session, update it
	if m.sess != nil && m.sess.ID == msg.sessionID {
		m.sess.Name = msg.newName
	}

	// Reload the session list
	return m.loadSessionList()
}

// renderRenameDialog renders the rename session dialog.
func (m *ChatModel) renderRenameDialog(content *strings.Builder, styles *sessionListStyles) {
	// Find the session name to display
	var sessionName string
	for _, sess := range m.availableSessions {
		if sess.ID == m.renameSessionID {
			sessionName = sess.Name
			break
		}
	}

	if sessionName == "" {
		sessionName = "Unknown Session"
	}

	info := fmt.Sprintf("✏️  Rename session '%s':", sessionName)
	content.WriteString(styles.warning.Render(info))
	content.WriteString("\n")
	content.WriteString(lipgloss.NewStyle().Padding(0, 2).Render(m.renameInput.View()))
}
