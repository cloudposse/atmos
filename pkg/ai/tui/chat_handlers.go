package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

// Init initializes the chat model.
func (m *ChatModel) Init() tea.Cmd {
	// Clean any ANSI escape sequences that may have leaked into textarea during initialization.
	// This handles OSC sequences like ]11;rgb:0000/0000/0000 that terminals send on startup.
	if m.textarea.Value() != "" {
		m.textarea.Reset()
	}

	return tea.Batch(
		textarea.Blink,
		m.spinner.Tick,
	)
}

// Update handles messages and updates the model state.
func (m *ChatModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var (
		cmd  tea.Cmd
		cmds []tea.Cmd
	)

	// Handle different message types.
	if handled, returnCmd := m.handleMessage(msg, &cmds); handled {
		if returnCmd != nil {
			return m, returnCmd
		}
	}

	// Update textarea only if not loading and in chat mode.
	if !m.isLoading && m.currentView == viewModeChat {
		m.textarea, cmd = m.textarea.Update(msg)
		cmds = append(cmds, cmd)

		// Strip any ANSI escape sequences that might be pasted.
		// Terminal emulators can send OSC sequences as input.
		if currentValue := m.textarea.Value(); currentValue != "" {
			cleanedValue := stripANSI(currentValue)
			if cleanedValue != currentValue {
				m.textarea.SetValue(cleanedValue)
			}
		}
	}

	// Update viewport.
	m.viewport, cmd = m.viewport.Update(msg)
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

// handleMessage processes different message types and returns whether it was handled.
//
//revive:disable:cyclomatic // Message handling naturally requires branching for different message types.
func (m *ChatModel) handleMessage(msg tea.Msg, cmds *[]tea.Cmd) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.handleWindowResize(msg)
		return true, nil

	case tea.KeyMsg:
		return m.handleKeyMessage(msg)

	case tea.MouseMsg:
		return m.handleMouseMessage(msg)

	case sendMessageMsg:
		return m.handleSendMessage(msg)

	case aiResponseMsg, aiErrorMsg:
		handled := m.handleAIMessage(msg)
		return handled, m.applyPendingTransitions()

	case compactStatusMsg:
		return m.handleCompactStatus(msg), nil

	case spinner.TickMsg:
		return m.handleSpinnerTick(msg, cmds), nil

	case sessionListLoadedMsg:
		m.handleSessionListLoaded(msg)
		return true, nil

	case sessionSwitchedMsg, sessionCreatedMsg, sessionDeletedMsg, providerSwitchedMsg, switchRepeatedMsg:
		return true, m.handleTransition(msg)

	case sessionRenamedMsg:
		return true, m.handleSessionRenamed(msg)

	case statusMsg:
		m.loadingText = string(msg)
		return true, nil

	case turnStepStartedMsg:
		m.turnSteps = append(m.turnSteps, turnStep(msg))
		return true, nil

	case turnStepFinishedMsg:
		m.finishLastTurnStep(msg.err)
		return true, nil
	}

	return false, nil
}

// handleKeyMessage handles keyboard input.
func (m *ChatModel) handleKeyMessage(msg tea.KeyMsg) (bool, tea.Cmd) {
	if keyCmd := m.handleKeyMsg(msg); keyCmd != nil {
		return true, keyCmd
	}
	// Fall through to update textarea with the key.
	return false, nil
}

// handleMouseMessage handles mouse input.
func (m *ChatModel) handleMouseMessage(msg tea.MouseMsg) (bool, tea.Cmd) {
	// Only handle left button presses.
	if msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return false, nil
	}

	// Only handle mouse clicks in create session view.
	if m.currentView != viewModeCreateSession {
		return false, nil
	}

	// Simple heuristic: clicks in upper area (rows 0-6) focus name field,
	// clicks in lower area (rows 7+) focus provider field.
	m.focusCreateFormField(msg.Y <= createFormNameFieldMaxRow)
	return true, nil
}

// focusCreateFormField focuses the name or provider field in the create session form.
func (m *ChatModel) focusCreateFormField(focusName bool) {
	if focusName {
		if m.createForm.focusedField != 0 {
			m.createForm.focusedField = 0
			m.createForm.nameInput.Focus()
		}
		return
	}

	if m.createForm.focusedField != 1 {
		m.createForm.focusedField = 1
		m.createForm.nameInput.Blur()
	}
}

// handleSendMessage handles user message sending.
func (m *ChatModel) handleSendMessage(msg sendMessageMsg) (bool, tea.Cmd) {
	// Create cancellable context for this AI request.
	// Providers managing their own timeout exclude approval waits from the deadline.
	// User can still cancel manually with Esc key if needed.
	ctx, cancel := m.requestContext()
	m.cancelFunc = cancel

	// Build the request before adding the message to the chat: it takes the conversation so
	// far and adds the message itself, so the message would otherwise be sent twice.
	request := m.getAIResponseWithContext(string(msg), ctx)

	m.addMessage(roleUser, string(msg))
	// Add to message history for navigation.
	m.messageHistory = append(m.messageHistory, string(msg))
	m.historyIndex = -1  // Reset history navigation.
	m.historyBuffer = "" // Clear history buffer.
	m.textarea.Reset()
	m.isLoading = true
	m.loadingText = "AI is thinking..."
	m.turnSteps = m.turnSteps[:0] // Reuse backing array; new turn starts with an empty step log.
	m.isCancelling = false

	m.updateViewportContent()
	return true, tea.Batch(m.spinner.Tick, request)
}

// handleAIMessage handles AI response and error messages.
func (m *ChatModel) handleAIMessage(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case aiResponseMsg:
		m.handleAIResponseMsg(msg)
	case aiErrorMsg:
		m.handleAIErrorMsg(msg)
	}
	m.isLoading = false
	m.isCancelling = false

	// Clean up cancel function.
	if m.cancelFunc != nil {
		m.cancelFunc()
		m.cancelFunc = nil
	}

	m.updateViewportContent()

	// Focus the textarea so the user can immediately type their next message.
	m.textarea.Focus()

	return true
}

// handleAIResponseMsg processes a successful AI response.
func (m *ChatModel) handleAIResponseMsg(msg aiResponseMsg) {
	// Track usage if available.
	if msg.usage != nil {
		m.lastUsage = msg.usage
		// Accumulate into cumulative usage.
		m.cumulativeUsage.InputTokens += msg.usage.InputTokens
		m.cumulativeUsage.OutputTokens += msg.usage.OutputTokens
		m.cumulativeUsage.TotalTokens += msg.usage.TotalTokens
		m.cumulativeUsage.CacheReadTokens += msg.usage.CacheReadTokens
		m.cumulativeUsage.CacheCreationTokens += msg.usage.CacheCreationTokens
	}

	// Add message with usage information if available.
	content := msg.content
	if msg.usage != nil && msg.usage.TotalTokens > 0 {
		usageInfo := formatUsage(msg.usage)
		if usageInfo != "" {
			content = fmt.Sprintf("%s\n\n---\n*Token usage: %s*", content, usageInfo)
		}
	}
	m.addMessage(roleAssistant, content)
}

// handleAIErrorMsg processes an AI error message.
func (m *ChatModel) handleAIErrorMsg(msg aiErrorMsg) {
	errorMsg := string(msg)
	// Don't show "Request cancelled" if user cancelled.
	if !m.isCancelling || errorMsg != "Request cancelled" {
		m.addMessage(roleSystem, fmt.Sprintf("Error: %s", errorMsg))
	} else if m.isCancelling {
		m.addMessage(roleSystem, "Request cancelled by user")
	}
}

// handleCompactStatus handles conversation compaction status updates. Compaction runs inside a
// turn, before its provider request: it only reports progress and never changes isLoading, which
// locks input and session switching until the turn's response arrives (handleAIMessage).
// Releasing it here would let the response be added to a session switched to in between.
func (m *ChatModel) handleCompactStatus(msg compactStatusMsg) bool {
	switch msg.stage {
	case "starting":
		// Show compacting message with spinner.
		compactMsg := fmt.Sprintf("Compacting conversation (%d messages)...", msg.messageCount)
		m.addMessage(roleSystem, compactMsg)

	case "completed":
		// Show completion message.
		successMsg := fmt.Sprintf("Conversation compacted successfully (%d messages summarized, ~%d tokens saved)",
			msg.messageCount, msg.savings)
		m.addMessage(roleSystem, successMsg)

	case "failed":
		// Show error message.
		if msg.err != nil {
			m.addMessage(roleSystem, fmt.Sprintf("Compaction failed: %v", msg.err))
		} else {
			m.addMessage(roleSystem, "Compaction failed")
		}
	}

	// Update viewport content after adding message.
	m.updateViewportContent()

	return true
}

// finishLastTurnStep marks the most recently started turn step done/failed. Steps run
// strictly sequentially within a turn, so "finished" always applies to the last entry.
func (m *ChatModel) finishLastTurnStep(err error) {
	if len(m.turnSteps) == 0 {
		return
	}
	last := &m.turnSteps[len(m.turnSteps)-1]
	last.duration = time.Since(last.startedAt)
	if err != nil {
		last.status = turnStepError
		last.err = err
		return
	}
	last.status = turnStepDone
}

// handleSpinnerTick handles spinner animation updates.
func (m *ChatModel) handleSpinnerTick(msg spinner.TickMsg, cmds *[]tea.Cmd) bool {
	if m.isLoading {
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		*cmds = append(*cmds, cmd)
	}
	return true
}

// handleProviderSwitched handles the result of an async provider switch.
func (m *ChatModel) handleProviderSwitched(msg providerSwitchedMsg) {
	if msg.err == nil {
		msg.err = m.configureProviderApproval(msg.newClient)
	}
	if msg.err != nil {
		m.addMessage(roleSystem, fmt.Sprintf("Error switching provider: %v", msg.err))
		m.updateViewportContent()
		return
	}

	// Replace the client, and make the provider the default for later client creation.
	m.useClient(msg.newClient, msg.provider)
	// Provider settings may be omitted (for example `claude-code: null`): use the client's model.
	model := providerModel(msg.providerConfig, msg.newClient)

	// Update session if available.
	if m.sess != nil {
		m.sess.Provider = msg.provider
		m.sess.Model = model

		// Persist session update asynchronously.
		if m.manager != nil {
			manager := m.manager
			sess := m.sess
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := manager.UpdateSession(ctx, sess); err != nil {
					log.Debugf("Failed to persist provider switch in session: %v", err)
				}
			}()
		}
	}

	// Add system message indicating the switch.
	providerName := providerMetaFor(msg.provider).Description
	m.addMessage(roleSystem, fmt.Sprintf("\U0001f504 Switched to %s (model: %s)\n\n%s", providerName, model, m.switchNotice()))

	// Force viewport update to show the message immediately.
	m.updateViewportContent()
}

// switchNotice tells what the provider the chat switched to gets of the conversation so far.
func (m *ChatModel) switchNotice() string {
	if m.autoCompactEnabled() {
		return "Starting fresh conversation with this provider. Auto-compact is enabled, so it can get a summary of the earlier messages."
	}
	return "Starting fresh conversation with this provider."
}

// handleWindowResize processes window size changes and adjusts UI components.
func (m *ChatModel) handleWindowResize(msg tea.WindowSizeMsg) {
	m.width = msg.Width
	m.height = msg.Height

	// Fixed textarea content height (5 lines); the box's own top/bottom border adds 2 more
	// rendered lines on top of this, for a total rendered height of 7.
	const textareaContentHeight = 5

	// Set textarea size.
	m.textarea.SetWidth(msg.Width - 4)
	m.textarea.SetHeight(textareaContentHeight)

	viewportHeight := m.calculateViewportHeight(msg.Height)
	m.updateViewportSize(msg.Width, viewportHeight)
	m.cleanTextareaANSI()
	m.recreateMarkdownRenderer(msg.Width)
	m.updateViewportContent()
}

// calculateViewportHeight calculates the viewport height from the total window height by
// actually measuring the rendered header and footer, rather than hardcoding their line
// counts — a hand-maintained line-count budget silently drifts out of sync every time
// header/footer styling changes (padding, borders, conditional lines), leaving a growing
// gap of unused space between the transcript and the footer instead of the footer sitting
// flush at the bottom.
func (m *ChatModel) calculateViewportHeight(totalHeight int) int {
	const separators = 2 // Blank-line separators between header/viewport/footer in View().

	nonViewportHeight := lipgloss.Height(m.headerView()) + lipgloss.Height(m.footerView()) + separators

	viewportHeight := totalHeight - nonViewportHeight
	if viewportHeight < minViewportHeight {
		viewportHeight = minViewportHeight
	}
	return viewportHeight
}

// updateViewportSize initializes or updates the viewport dimensions.
func (m *ChatModel) updateViewportSize(width, height int) {
	const headerHeight = 4

	if !m.ready {
		m.viewport = viewport.New(width, height)
		m.viewport.YPosition = headerHeight + 1
		m.ready = true
	} else {
		m.viewport.Width = width
		m.viewport.Height = height
	}
}

// cleanTextareaANSI strips ANSI escape sequences from the textarea.
func (m *ChatModel) cleanTextareaANSI() {
	currentValue := m.textarea.Value()
	if currentValue == "" {
		return
	}

	cleanedValue := stripANSI(currentValue)
	if cleanedValue != currentValue {
		m.textarea.SetValue(cleanedValue)
	}
}

// recreateMarkdownRenderer creates a new markdown renderer with the given width.
func (m *ChatModel) recreateMarkdownRenderer(windowWidth int) {
	width := windowWidth - 4
	if width < minMarkdownWidth {
		width = minMarkdownWidth
	}

	renderer, err := glamour.NewTermRenderer(buildGlamourOptions(width, m.atmosConfig)...)
	if err != nil {
		log.Debugf("Failed to recreate markdown renderer on resize: %v", err)
		return
	}

	m.markdownRenderer = renderer
	m.renderedMessages = make([]string, 0) // Clear cache.
}

// View renders the chat interface.
func (m *ChatModel) View() string {
	if !m.ready {
		return fmt.Sprintf("\n  %s Initializing Atmos AI Chat...", m.spinner.View())
	}

	// Render appropriate view based on current mode.
	switch m.currentView {
	case viewModeSessionList:
		return m.sessionListView()
	case viewModeCreateSession:
		return m.createSessionView()
	case viewModeProviderSelect:
		return m.providerSelectView()
	case viewModeSkillSelect:
		return m.skillSelectView()
	default:
		return fmt.Sprintf("%s\n%s\n%s", m.headerView(), m.viewport.View(), m.footerView())
	}
}

// headerView renders the assistant title, guidance, and current session details.
func (m *ChatModel) headerView() string {
	title := "Atmos AI Assistant"
	subtitle := "Ask questions about your infrastructure, components, and stacks"

	titleStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		Bold(true).
		Padding(0, 1)

	subtitleStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Padding(0, 1)

	sessionStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Italic(true).
		Padding(0, 1)

	lines := []string{
		titleStyle.Render(title),
		subtitleStyle.Render(subtitle),
	}

	// Add session info if available.
	if m.sess != nil {
		sessionInfo := fmt.Sprintf("Session: %s | Created: %s | Messages: %d",
			m.sess.Name,
			m.sess.CreatedAt.Format("Jan 02, 15:04"),
			len(m.messages))
		lines = append(lines, sessionStyle.Render(sessionInfo))
	}

	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

func (m *ChatModel) footerView() string {
	var content string

	if m.isLoading {
		content = m.loadingFooterContent()
	} else {
		content = m.inputFooterContent()
	}

	// No top border here: the input box frames itself, and a second horizontal rule right
	// above it just reads as a redundant, disconnected line.
	footerStyle := lipgloss.NewStyle().Padding(1, 0)

	return footerStyle.Render(content)
}

// loadingFooterContent renders the footer when AI is processing.
func (m *ChatModel) loadingFooterContent() string {
	cancelHint := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Italic(true).
		Render("(Press Esc to cancel)")

	usageStr := ""
	if m.cumulativeUsage.TotalTokens > 0 {
		usageStr = fmt.Sprintf(" \u00b7 %s tokens", formatTokenCount(m.cumulativeUsage.TotalTokens))
	}

	if len(m.turnSteps) == 0 {
		loadingText := m.loadingText
		if loadingText == "" {
			loadingText = "AI is thinking..."
		}
		return fmt.Sprintf("%s %s%s %s", m.spinner.View(), loadingText, usageStr, cancelHint)
	}

	return m.renderTurnSteps(usageStr, cancelHint)
}

// inputFooterContent renders the footer with the input area.
func (m *ChatModel) inputFooterContent() string {
	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Italic(true)

	help := helpStyle.Render("Enter: Send | Ctrl+J: Newline | Ctrl+L: Sessions | Ctrl+N: New | Ctrl+P: Provider | Ctrl+A: Skill | Alt+Drag: Select Text | Ctrl+C: Quit")
	return fmt.Sprintf("%s\n%s", m.textarea.View(), help)
}
