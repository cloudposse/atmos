package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/agent/anthropic"
	"github.com/cloudposse/atmos/pkg/ai/agent/azureopenai"
	"github.com/cloudposse/atmos/pkg/ai/agent/bedrock"
	"github.com/cloudposse/atmos/pkg/ai/agent/claudecode"
	"github.com/cloudposse/atmos/pkg/ai/agent/codexcli"
	"github.com/cloudposse/atmos/pkg/ai/agent/copilotcli"
	"github.com/cloudposse/atmos/pkg/ai/agent/deepseek"
	"github.com/cloudposse/atmos/pkg/ai/agent/gemini"
	"github.com/cloudposse/atmos/pkg/ai/agent/geminicli"
	"github.com/cloudposse/atmos/pkg/ai/agent/github"
	"github.com/cloudposse/atmos/pkg/ai/agent/grok"
	"github.com/cloudposse/atmos/pkg/ai/agent/ollama"
	"github.com/cloudposse/atmos/pkg/ai/agent/openai"
	"github.com/cloudposse/atmos/pkg/ai/agent/opencode"
	"github.com/cloudposse/atmos/pkg/ai/agent/openrouter"
	"github.com/cloudposse/atmos/pkg/ai/agent/zai"
	"github.com/cloudposse/atmos/pkg/ai/instructions"
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/skills"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

// ClientFactory creates a client for the default provider of atmosConfig.
type ClientFactory func(atmosConfig *schema.AtmosConfiguration) (ai.Client, error)

// ChatOptions holds all parameters needed to start a chat session.
type ChatOptions struct {
	Client        ai.Client
	AtmosConfig   *schema.AtmosConfiguration
	Manager       *session.Manager
	Session       *session.Session
	Executor      *tools.Executor
	MemoryMgr     *instructions.Manager
	ClientFactory ClientFactory // Creates the client when the chat changes its provider; ai.NewClient when nil.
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

// switchProviderAsync initiates an asynchronous provider switch to avoid blocking the UI.
// PERFORMANCE: Creating AI clients can take 1-3 seconds, so we do it async.
func (m *ChatModel) switchProviderAsync(provider string) tea.Cmd {
	atmosConfig := m.configSnapshot()
	return func() tea.Msg {
		providerConfig, newClient, err := m.newProviderClient(atmosConfig, provider)
		return providerSwitchedMsg{
			provider:       provider,
			providerConfig: providerConfig,
			newClient:      newClient,
			err:            err,
		}
	}
}

// configSnapshot returns a copy of the chat's configuration for a background command. It must be
// taken on the UI goroutine, which changes the default provider of the configuration.
func (m *ChatModel) configSnapshot() *schema.AtmosConfiguration {
	if m.atmosConfig == nil {
		return nil
	}
	snapshot := *m.atmosConfig
	return &snapshot
}

// newProviderClient creates a client for provider. The client is built from a copy of
// atmosConfig (see configSnapshot) with provider as the default, so concurrent switches never
// share or modify the chat's configuration from a background command; the caller makes provider
// the default on the UI goroutine once the switch succeeds. The provider's settings are returned
// too; they are nil when atmos.yaml does not list the provider, or lists it without settings.
// The provider itself decides whether it is available without them.
// PERFORMANCE: creating a client can take 1-3 seconds, so callers run this asynchronously.
func (m *ChatModel) newProviderClient(atmosConfig *schema.AtmosConfiguration, provider string) (*schema.AIProviderConfig, ai.Client, error) {
	if atmosConfig == nil {
		return nil, nil, errUtils.ErrAIConfigNil
	}

	// Create new client with the provider as the default.
	switchConfig := *atmosConfig
	switchConfig.AI.DefaultProvider = provider
	factory := m.clientFactory
	if factory == nil {
		factory = ai.NewClient
	}
	newClient, err := factory(&switchConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create new client for provider %s: %w", provider, err)
	}
	return atmosConfig.AI.Providers[provider], newClient, nil
}

// useClient makes client, which sends to provider, the chat's client, and makes the provider the
// default for later client creation.
func (m *ChatModel) useClient(client ai.Client, provider string) {
	m.client = client
	m.clientProvider = provider
	if m.atmosConfig != nil {
		m.atmosConfig.AI.DefaultProvider = provider
	}
}

// usesFallbackProvider reports whether the chat continues a session with another provider than the
// session's, because that one is not available.
func (m *ChatModel) usesFallbackProvider() bool {
	return m.sess != nil && m.sess.Provider != "" && m.sess.Provider != m.getCurrentProvider()
}

// notifyProviderMismatch tells the user when the chat uses a fallback provider. The messages of
// the session stay visible, but only those exchanged with that provider are sent to it, and no summary.
func (m *ChatModel) notifyProviderMismatch() {
	if !m.usesFallbackProvider() {
		return
	}
	m.addMessage(roleSystem, fmt.Sprintf("This session was using %s, which is not available. You are now using %s. Earlier messages exchanged with other providers are not sent to it.",
		m.sess.Provider, m.getCurrentProvider()))
}

// sessionClient returns a client for the session's provider, or nil to keep the current client:
// when it already sends to that provider, or when that provider is not available.
func (m *ChatModel) sessionClient(atmosConfig *schema.AtmosConfiguration, sess *session.Session, currentProvider string) ai.Client {
	if sess.Provider == "" || sess.Provider == currentProvider {
		return nil
	}
	_, client, err := m.newProviderClient(atmosConfig, sess.Provider)
	if err == nil {
		err = m.configureProviderApproval(client)
	}
	if err != nil {
		log.Debugf("Keeping provider %s for session %s: %v", currentProvider, sess.Name, err)
		return nil
	}
	return client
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

// isCurrentSession reports whether sess is the session the chat already has.
func (m *ChatModel) isCurrentSession(sess *session.Session) bool {
	return m.sess != nil && sess != nil && m.sess.ID == sess.ID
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

// defaultBadgeColor is the badge color of a provider without its own color.
const defaultBadgeColor = "240"

// providerMeta describes how a provider is shown in the chat pickers and session list.
type providerMeta struct {
	DisplayName  string // Name in the create-session form.
	Description  string // Line in the provider switcher.
	Label        string // Short name for session badges and the session filter.
	BadgeColor   string // Badge color in the session list.
	DefaultModel string // Model the client uses when none is configured.
}

// providerOrder is the display order of the providers the chat UI knows. Other registered
// providers are listed after these, sorted by name.
var providerOrder = []string{
	anthropic.ProviderName,
	openai.ProviderName,
	gemini.ProviderName,
	github.ProviderName,
	grok.ProviderName,
	ollama.ProviderName,
	bedrock.ProviderName,
	azureopenai.ProviderName,
	deepseek.ProviderName,
	openrouter.ProviderName,
	zai.ProviderName,
	claudecode.ProviderName,
	codexcli.ProviderName,
	copilotcli.ProviderName,
	geminicli.ProviderName,
	opencode.ProviderName,
}

// providerCatalog holds the display details of the providers the chat UI knows. CLI
// providers report their provider name as the model when none is configured.
var providerCatalog = map[string]providerMeta{
	anthropic.ProviderName: {
		DisplayName: "Anthropic (Claude)", Description: "Anthropic (Claude) - Industry-leading reasoning and coding",
		Label: "Claude", BadgeColor: theme.ColorCyan, DefaultModel: anthropic.DefaultModel,
	},
	openai.ProviderName: {
		DisplayName: "OpenAI (GPT)", Description: "OpenAI (GPT) - Most popular, widely adopted models",
		Label: "GPT", BadgeColor: theme.ColorGreen, DefaultModel: openai.DefaultModel,
	},
	gemini.ProviderName: {
		DisplayName: "Google (Gemini)", Description: "Google (Gemini) - Strong multimodal capabilities",
		Label: "Gemini", BadgeColor: theme.ColorYellow, DefaultModel: gemini.DefaultModel,
	},
	github.ProviderName: {
		DisplayName: "GitHub Models", Description: "GitHub Models - Zero-secret CI with the built-in GITHUB_TOKEN",
		Label: "GitHub", BadgeColor: theme.ColorGray, DefaultModel: github.DefaultModel,
	},
	grok.ProviderName: {
		DisplayName: "xAI (Grok)", Description: "xAI (Grok) - Real-time data access",
		Label: "Grok", BadgeColor: theme.ColorPink, DefaultModel: grok.DefaultModel,
	},
	ollama.ProviderName: {
		DisplayName: "Ollama (Local)", Description: "Ollama - Local models for privacy and offline use",
		Label: "Ollama", BadgeColor: theme.ColorBlue, DefaultModel: ollama.DefaultModel,
	},
	bedrock.ProviderName: {
		DisplayName: "AWS Bedrock", Description: "AWS Bedrock - Enterprise-grade AI with AWS security and compliance",
		Label: "Bedrock", BadgeColor: theme.ColorOrange, DefaultModel: bedrock.DefaultModel,
	},
	azureopenai.ProviderName: {
		DisplayName: "Azure OpenAI", Description: "Azure OpenAI - Enterprise OpenAI with Microsoft Azure integration",
		Label: "Azure", BadgeColor: theme.ColorBlue, DefaultModel: azureopenai.DefaultModel,
	},
	deepseek.ProviderName: {
		DisplayName: "DeepSeek", Description: "DeepSeek - Cost-efficient reasoning and coding models",
		Label: "DeepSeek", BadgeColor: theme.ColorBlue, DefaultModel: deepseek.DefaultModel,
	},
	openrouter.ProviderName: {
		DisplayName: "OpenRouter", Description: "OpenRouter - Many models behind one API key",
		Label: "OpenRouter", BadgeColor: theme.ColorGray, DefaultModel: openrouter.DefaultModel,
	},
	zai.ProviderName: {
		DisplayName: "Z.AI (GLM)", Description: "Z.AI (GLM) - GLM models from Zhipu AI",
		Label: "Z.AI", BadgeColor: theme.ColorGray, DefaultModel: zai.DefaultModel,
	},
	claudecode.ProviderName: {
		DisplayName: "Claude Code (CLI)", Description: "Claude Code - Local Claude Code CLI with your subscription",
		Label: "Claude Code", BadgeColor: theme.ColorCyan, DefaultModel: claudecode.ProviderName,
	},
	codexcli.ProviderName: {
		DisplayName: "Codex (CLI)", Description: "Codex CLI - Local OpenAI Codex CLI",
		Label: "Codex", BadgeColor: theme.ColorGreen, DefaultModel: codexcli.ProviderName,
	},
	copilotcli.ProviderName: {
		DisplayName: "GitHub Copilot (CLI)", Description: "GitHub Copilot CLI - Local GitHub Copilot CLI",
		Label: "Copilot", BadgeColor: theme.ColorGray, DefaultModel: copilotcli.ProviderName,
	},
	geminicli.ProviderName: {
		DisplayName: "Gemini (CLI)", Description: "Gemini CLI - Local Google Gemini CLI",
		Label: "Gemini CLI", BadgeColor: theme.ColorYellow, DefaultModel: geminicli.ProviderName,
	},
	opencode.ProviderName: {
		DisplayName: "OpenCode (CLI)", Description: "OpenCode - Local OpenCode CLI",
		Label: "OpenCode", BadgeColor: theme.ColorGray, DefaultModel: opencode.ProviderName,
	},
}

// providerMetaFor returns the display details of a provider. An unknown provider is shown
// by its name.
func providerMetaFor(name string) providerMeta {
	if meta, ok := providerCatalog[name]; ok {
		return meta
	}
	return providerMeta{DisplayName: name, Description: name, Label: name, BadgeColor: defaultBadgeColor}
}

// orderProviderNames sorts provider names by providerOrder; names not in it follow, sorted.
func orderProviderNames(names []string) []string {
	rank := make(map[string]int, len(providerOrder))
	for i, name := range providerOrder {
		rank[name] = i
	}
	ordered := append([]string(nil), names...)
	sort.SliceStable(ordered, func(i, j int) bool {
		ri, iKnown := rank[ordered[i]]
		rj, jKnown := rank[ordered[j]]
		switch {
		case iKnown && jKnown:
			return ri < rj
		case iKnown != jKnown:
			return iKnown
		default:
			return ordered[i] < ordered[j]
		}
	})
	return ordered
}

// registeredProviderNames returns every registered provider, in display order.
func registeredProviderNames() []string {
	return orderProviderNames(airegistry.Names())
}

// providerNames returns the providers offered by the chat pickers: the registered providers
// configured in atmos.yaml, or every registered provider when none of them is configured.
func (m *ChatModel) providerNames() []string {
	all := registeredProviderNames()
	if m.atmosConfig == nil || len(m.atmosConfig.AI.Providers) == 0 {
		return all
	}

	configured := make([]string, 0, len(m.atmosConfig.AI.Providers))
	for _, name := range all {
		if _, ok := m.atmosConfig.AI.Providers[name]; ok {
			configured = append(configured, name)
		}
	}
	if len(configured) == 0 {
		return all
	}
	return configured
}

// sessionFilters returns the session list filters: all, the providers offered by the pickers,
// and any other provider used by a listed session.
func (m *ChatModel) sessionFilters() []string {
	names := m.providerNames()
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = true
	}

	var extra []string
	for _, sess := range m.availableSessions {
		if sess == nil || sess.Provider == "" || seen[sess.Provider] {
			continue
		}
		seen[sess.Provider] = true
		extra = append(extra, sess.Provider)
	}

	filters := append([]string{filterAll}, names...)
	return append(filters, orderProviderNames(extra)...)
}
