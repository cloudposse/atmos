package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/instructions"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/skills"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

// ChatOptions holds all parameters needed to start a chat session.
type ChatOptions struct {
	Client      ai.Client
	AtmosConfig *schema.AtmosConfiguration
	Manager     *session.Manager
	Session     *session.Session
	Executor    *tools.Executor
	MemoryMgr   *instructions.Manager
}

// RunChat starts the chat TUI with the provided options.
func RunChat(opts ChatOptions) error {
	model, err := NewChatModel(ChatModelParams(opts))
	if err != nil {
		return fmt.Errorf("failed to create chat model: %w", err)
	}

	// Add welcome message only if this is a new session (no existing messages).
	if len(model.messages) == 0 {
		model.addWelcomeMessage()
	} else {
		// Resuming existing session.
		sessionName := "session"
		if opts.Session != nil {
			sessionName = opts.Session.Name
		}
		model.addMessage(roleSystem, fmt.Sprintf("Resumed session: %s (%d messages)", sessionName, len(model.messages)))
	}

	model.updateViewportContent()

	p := tea.NewProgram(
		model,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(), // Enable mouse wheel scrolling.
	)

	// Store program reference for sending messages from callbacks.
	model.program = p

	_, err = p.Run()
	return err
}

// providerChoice is a provider entry in the provider switcher.
type providerChoice struct {
	Name        string
	Description string
}

// getConfiguredProviders returns the providers offered by the provider switcher: the
// registered providers configured in atmos.yaml, or every registered provider when none is.
func (m *ChatModel) getConfiguredProviders() []providerChoice {
	names := m.providerNames()
	choices := make([]providerChoice, 0, len(names))
	for _, name := range names {
		choices = append(choices, providerChoice{Name: name, Description: providerMetaFor(name).Description})
	}
	return choices
}

// ProviderWithModel represents a provider with its configured model.
type ProviderWithModel struct {
	Name        string
	DisplayName string
	Model       string
}

// getConfiguredProvidersForCreate returns the providers offered by the create-session form,
// with the model from atmos.yaml or, when omitted, the model the client falls back to.
func (m *ChatModel) getConfiguredProvidersForCreate() []ProviderWithModel {
	names := m.providerNames()
	providers := make([]ProviderWithModel, 0, len(names))
	for _, name := range names {
		meta := providerMetaFor(name)
		model := meta.DefaultModel
		if m.atmosConfig != nil {
			if providerConfig := m.atmosConfig.AI.Providers[name]; providerConfig != nil && providerConfig.Model != "" {
				model = providerConfig.Model
			}
		}
		providers = append(providers, ProviderWithModel{Name: name, DisplayName: meta.DisplayName, Model: model})
	}
	return providers
}

// providerSelectView renders the provider selection interface.
func (m *ChatModel) providerSelectView() string {
	var content strings.Builder

	// Title.
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		MarginBottom(1)
	content.WriteString(titleStyle.Render("Switch AI Provider"))
	content.WriteString(newlineChar)

	// Help text.
	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Margin(0, 0, 1, 0)
	content.WriteString(helpStyle.Render("\u2191/\u2193: Navigate | Enter: Select | Esc/q: Cancel"))
	content.WriteString(doubleNewline)

	// Determine current provider.
	currentProvider := m.getCurrentProvider()

	// Render provider list.
	configuredProviders := m.getConfiguredProviders()
	for i, provider := range configuredProviders {
		line := m.renderProviderLine(i, provider.Name, provider.Description, currentProvider)
		content.WriteString(line)
		content.WriteString(doubleNewline)
	}

	return content.String()
}

// getCurrentProvider returns the name of the currently active provider: the one the chat's
// client sends to when it is known, so messages of another provider are never sent to it.
// Otherwise it is the persisted session's provider when session persistence is enabled, the
// active atmosConfig default, or providerAnthropic as a last resort. Session persistence (ai.sessions.enabled) is opt-in and off by default, so the
// atmosConfig fallback is what makes the common case resolve to a real provider name.
func (m *ChatModel) getCurrentProvider() string {
	switch {
	case m.clientProvider != "":
		return m.clientProvider
	case m.sess != nil && m.sess.Provider != "":
		return m.sess.Provider
	case m.atmosConfig != nil && m.atmosConfig.AI.DefaultProvider != "":
		return m.atmosConfig.AI.DefaultProvider
	default:
		return providerAnthropic
	}
}

// renderProviderLine renders a single provider entry in the selection list.
func (m *ChatModel) renderProviderLine(index int, name, description, currentProvider string) string {
	prefix := "  "
	if index == m.selectedProviderIdx {
		prefix = "\u25b6 "
	}

	providerInfo := fmt.Sprintf("%s%s", prefix, name)
	if name == currentProvider {
		providerInfo += " (current)"
	}
	providerInfo += fmt.Sprintf("\n    %s", description)

	selectedStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		Background(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted))
	currentStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success))
	normalStyle := lipgloss.NewStyle()

	switch {
	case index == m.selectedProviderIdx:
		return selectedStyle.Render(providerInfo)
	case name == currentProvider:
		return currentStyle.Render(providerInfo)
	default:
		return normalStyle.Render(providerInfo)
	}
}

// getSkillIcon returns the icon/emoji for a given skill.
func getSkillIcon(skillName string) string {
	icons := map[string]string{
		"general":            "\U0001f916", // Robot - general purpose.
		"stack-analyzer":     "\U0001f4ca", // Chart - data analysis.
		"component-refactor": "\U0001f527", // Wrench - fixing/building.
		"security-auditor":   "\U0001f512", // Lock - security.
		"config-validator":   "\u2705",     // Checkmark - validation.
	}

	if icon, ok := icons[skillName]; ok {
		return icon
	}
	return "\U0001f916" // Default to robot icon.
}

// skillSelectView renders the skill selection interface.
func (m *ChatModel) skillSelectView() string {
	var content strings.Builder

	// Title.
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		MarginBottom(1)
	content.WriteString(titleStyle.Render("Switch AI Skill"))
	content.WriteString(newlineChar)

	// Help text.
	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)).
		Margin(0, 0, 1, 0)
	content.WriteString(helpStyle.Render("\u2191/\u2193: Navigate | Enter: Select | Esc/q: Cancel"))
	content.WriteString(doubleNewline)

	// Current skill indicator.
	currentSkillName := ""
	if m.currentSkill != nil {
		currentSkillName = m.currentSkill.Name
	}

	// Render skill list.
	availableSkills := m.skillRegistry.List()
	for i, skill := range availableSkills {
		line := m.renderSkillLine(i, skill, currentSkillName)
		content.WriteString(line)
		content.WriteString(doubleNewline)
	}

	return content.String()
}

// renderSkillLine renders a single skill entry in the selection list.
func (m *ChatModel) renderSkillLine(index int, skill *skills.Skill, currentSkillName string) string {
	prefix := "  "
	if index == m.selectedSkillIdx {
		prefix = "\u25b6 "
	}

	skillIcon := getSkillIcon(skill.Name)
	skillInfo := fmt.Sprintf("%s%s %s", prefix, skillIcon, skill.DisplayName)
	if skill.Name == currentSkillName {
		skillInfo += " (current)"
	}
	if skill.IsBuiltIn {
		skillInfo += " [built-in]"
	}
	skillInfo += fmt.Sprintf("\n    %s", skill.Description)

	selectedStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Link)).
		Background(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted))
	currentStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success))
	normalStyle := lipgloss.NewStyle()

	switch {
	case index == m.selectedSkillIdx:
		return selectedStyle.Render(skillInfo)
	case skill.Name == currentSkillName:
		return currentStyle.Render(skillInfo)
	default:
		return normalStyle.Render(skillInfo)
	}
}
