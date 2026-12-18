package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	// Form field constants.
	sessionNameCharLimit = 100
	sessionNameWidth     = 50
)

// createSessionForm holds the state of the create session form.
type createSessionForm struct {
	nameInput        textinput.Model
	selectedProvider int
	error            string
	focusedField     int // 0 = name, 1 = provider.
}

// newCreateSessionForm creates a new create session form.
func newCreateSessionForm() createSessionForm {
	ti := textinput.New()
	ti.Placeholder = "Enter session name"
	ti.PromptStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetBorderColor()))
	ti.PlaceholderStyle = theme.GetCurrentStyles().Muted
	ti.Focus()
	ti.CharLimit = sessionNameCharLimit
	ti.Width = sessionNameWidth

	return createSessionForm{
		nameInput:        ti,
		selectedProvider: 0, // Default to Anthropic.
		focusedField:     0, // Start with name input focused.
	}
}

// sessionCreatedMsg is sent when a new session has been created.
type sessionCreatedMsg struct {
	session *session.Session
	// client is the new session's provider client when it differs from the current provider.
	client  ai.Client
	current string // The chat's provider when the form was submitted.
	err     error
}

// handleCreateSessionKeys processes keyboard input for the create session form.
//
//revive:disable:cyclomatic // TUI keyboard handlers naturally have high complexity.
func (m *ChatModel) handleCreateSessionKeys(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		return m.cancelCreateSession()
	case "tab", "shift+tab":
		m.toggleCreateFormFocus()
		return noopCmd()
	case "up", "k":
		m.navigateCreateFormProvider(-1)
		return noopCmd()
	case "down", "j":
		m.navigateCreateFormProvider(1)
		return noopCmd()
	case "enter":
		return m.submitCreateSession()
	}

	// Update name input if focused.
	if m.createForm.focusedField == 0 {
		var cmd tea.Cmd
		m.createForm.nameInput, cmd = m.createForm.nameInput.Update(msg)
		return cmd
	}

	return noopCmd()
}

// cancelCreateSession returns to the previous view.
func (m *ChatModel) cancelCreateSession() tea.Cmd {
	if m.manager != nil {
		m.currentView = viewModeSessionList
		return m.loadSessionList()
	}
	m.currentView = viewModeChat
	m.textarea.Focus()
	return noopCmd()
}

// toggleCreateFormFocus toggles between name input and provider selection.
func (m *ChatModel) toggleCreateFormFocus() {
	if m.createForm.focusedField == 0 {
		m.createForm.focusedField = 1
		m.createForm.nameInput.Blur()
	} else {
		m.createForm.focusedField = 0
		m.createForm.nameInput.Focus()
	}
}

// navigateCreateFormProvider moves the provider selection in the given direction.
func (m *ChatModel) navigateCreateFormProvider(direction int) {
	// If name field is focused, switch to provider field first.
	if m.createForm.focusedField == 0 {
		m.createForm.focusedField = 1
		m.createForm.nameInput.Blur()
	}

	configuredProviders := m.getConfiguredProvidersForCreate()
	if len(configuredProviders) == 0 {
		return
	}

	m.createForm.selectedProvider += direction
	if m.createForm.selectedProvider < 0 {
		m.createForm.selectedProvider = len(configuredProviders) - 1
	} else if m.createForm.selectedProvider >= len(configuredProviders) {
		m.createForm.selectedProvider = 0
	}
}

// submitCreateSession validates and submits the create session form.
func (m *ChatModel) submitCreateSession() tea.Cmd {
	// Read the form and the chat's state now, before the command runs in the background.
	name := strings.TrimSpace(m.createForm.nameInput.Value())
	selected := m.createForm.selectedProvider
	configuredProviders := m.getConfiguredProvidersForCreate()
	currentProvider := m.getCurrentProvider()
	atmosConfig := m.configSnapshot()
	// Get current skill name (default to empty string if not set).
	skillName := ""
	if m.currentSkill != nil {
		skillName = m.currentSkill.Name
	}

	return func() tea.Msg {
		if m.manager == nil {
			return sessionCreatedMsg{err: errUtils.ErrAISessionManagerNotAvailable}
		}

		// Validate name.
		if name == "" {
			return sessionCreatedMsg{err: errUtils.ErrAISessionNameEmpty}
		}

		// Get selected provider from atmos.yaml configuration.
		if selected >= len(configuredProviders) {
			return sessionCreatedMsg{err: errUtils.ErrAIInvalidProviderSelection}
		}
		provider := configuredProviders[selected]

		// A session for another provider needs that provider's client. Create it first, so a
		// failure leaves the current session and client in place.
		var client ai.Client
		if provider.Name != currentProvider {
			var err error
			if _, client, err = m.newProviderClient(atmosConfig, provider.Name); err != nil {
				return sessionCreatedMsg{err: err}
			}
			if err := m.configureProviderApproval(client); err != nil {
				return sessionCreatedMsg{err: err}
			}
		}

		// Create session.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		sess, err := m.manager.CreateSession(
			ctx,
			session.CreateSessionParams{
				Name:     name,
				Model:    provider.Model,
				Provider: provider.Name,
				Skill:    skillName,
			},
		)
		if err != nil {
			return sessionCreatedMsg{err: fmt.Errorf("failed to create session: %w", err)}
		}

		return sessionCreatedMsg{session: sess, client: client, current: currentProvider}
	}
}

// handleSessionCreated processes the session created message.
func (m *ChatModel) handleSessionCreated(msg sessionCreatedMsg) tea.Cmd {
	if msg.err != nil {
		m.createForm.error = msg.err.Error()
		return nil
	}
	if m.needsSessionClient(msg.session, msg.client, msg.current) {
		// The session exists: close the form, and switch to it with its provider's client.
		m.createForm = newCreateSessionForm()
		m.currentView = viewModeChat
		return m.switchSession(msg.session)
	}

	// Switch to the newly created session, and to its provider's client.
	if msg.client != nil {
		m.useClient(msg.client, msg.session.Provider)
	}
	m.sess = msg.session
	m.messages = make([]ChatMessage, 0)
	m.updateViewportContent()
	m.currentView = viewModeChat
	m.textarea.Focus()
	m.createForm = newCreateSessionForm()

	// Add welcome message.
	m.addWelcomeMessage()
	m.updateViewportContent()
	return nil
}

// createSessionView renders the create session form.
func (m *ChatModel) createSessionView() string {
	var content strings.Builder

	m.renderCreateFormTitle(&content)
	m.renderCreateFormError(&content)
	m.renderCreateFormNameInput(&content)
	m.renderCreateFormProviderList(&content)
	m.renderCreateFormHelp(&content)

	return content.String()
}

// renderCreateFormTitle renders the form title.
func (m *ChatModel) renderCreateFormTitle(content *strings.Builder) {
	titleStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		Bold(true).
		Padding(1, 2)
	content.WriteString(titleStyle.Render("Create New Session"))
	content.WriteString(newlineChar + newlineChar)
}

// renderCreateFormError renders the error message if present.
func (m *ChatModel) renderCreateFormError(content *strings.Builder) {
	if m.createForm.error == "" {
		return
	}

	errorStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Error)).
		Padding(0, 2)
	content.WriteString(errorStyle.Render(fmt.Sprintf("\u274c Error: %s", m.createForm.error)))
	content.WriteString(newlineChar + newlineChar)
}

// renderCreateFormNameInput renders the name input field.
func (m *ChatModel) renderCreateFormNameInput(content *strings.Builder) {
	nameLabel := "Session Name:"
	if m.createForm.focusedField == 0 {
		nameLabel = "\u2192 Session Name:"
	}

	labelStyle := lipgloss.NewStyle().
		Padding(0, 2).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success))

	content.WriteString(labelStyle.Render(nameLabel))
	content.WriteString(newlineChar)
	content.WriteString(lipgloss.NewStyle().Padding(0, 4).Render(m.createForm.nameInput.View()))
	content.WriteString(newlineChar + newlineChar)
}

// renderCreateFormProviderList renders the provider selection list.
func (m *ChatModel) renderCreateFormProviderList(content *strings.Builder) {
	providerLabel := "Provider:"
	if m.createForm.focusedField == 1 {
		providerLabel = "\u2192 Provider:"
	}

	labelStyle := lipgloss.NewStyle().
		Padding(0, 2).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success))

	content.WriteString(labelStyle.Render(providerLabel))
	content.WriteString(newlineChar)

	configuredProviders := m.getConfiguredProvidersForCreate()
	for i, provider := range configuredProviders {
		line := m.renderCreateFormProviderOption(i, provider)
		content.WriteString(line)
		content.WriteString(newlineChar)
	}

	content.WriteString(newlineChar)
}

// renderCreateFormProviderOption renders a single provider option in the create form.
func (m *ChatModel) renderCreateFormProviderOption(index int, provider ProviderWithModel) string {
	var style lipgloss.Style
	prefix := "\u25cb "

	if index == m.createForm.selectedProvider {
		prefix = "\u25cf "
		if m.createForm.focusedField == 1 {
			style = lipgloss.NewStyle().
				Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success)).
				Bold(true).
				Padding(0, 4)
		} else {
			style = lipgloss.NewStyle().
				Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
				Padding(0, 4)
		}
	} else {
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
			Padding(0, 4)
	}

	modelInfo := fmt.Sprintf("%s%s (%s)", prefix, provider.DisplayName, provider.Model)
	return style.Render(modelInfo)
}

// renderCreateFormHelp renders the help text.
func (m *ChatModel) renderCreateFormHelp(content *strings.Builder) {
	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Italic(true).
		Padding(0, 2)

	help := "Tab: Switch field | \u2191/\u2193: Select provider | Enter: Create | Esc: Cancel | Ctrl+C: Quit"
	content.WriteString(helpStyle.Render(help))
}
