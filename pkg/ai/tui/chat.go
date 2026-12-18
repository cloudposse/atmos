package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/instructions"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/skills"
	"github.com/cloudposse/atmos/pkg/ai/skills/marketplace"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	aiTypes "github.com/cloudposse/atmos/pkg/ai/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
	"github.com/cloudposse/atmos/pkg/version"
)

const (
	// DefaultViewportWidth is the default width for the chat viewport before window sizing.
	DefaultViewportWidth = 80
	// DefaultViewportHeight is the default height for the chat viewport before window sizing.
	DefaultViewportHeight = 20

	// Markdown rendering constants.
	minMarkdownWidth = 20
	newlineChar      = "\n"

	// Message roles.
	roleUser      = "user"
	roleAssistant = "assistant"
	roleSystem    = "system"

	// Layout constants.
	minViewportHeight = 10

	// Mouse click boundary for create session form fields.
	createFormNameFieldMaxRow = 6

	// Content detection constants.
	yamlDetectionMaxLines  = 10
	tablePipeCheckMaxLines = 5
	pipeChar               = "|"

	// Token formatting constants.
	tokensPerK            = 1000
	tokensPerM            = 1000000
	tokensPerKF           = 1000.0
	tokensPerMF           = 1000000.0
	tokenDisplayThreshold = 10

	// Token estimation multiplier (average tokens per word for English text).
	tokenEstimationMultiplier = 1.3

	// Display truncation constants.
	commandDisplayMaxLen = 80
	commandTruncatedLen  = 77
	valueDisplayMaxLen   = 50
	valueTruncatedLen    = 47

	// Markdown separator for combining response sections.
	markdownSeparator = "\n\n---\n\n"

	// Default provider/model constants.
	providerAnthropic = "anthropic"
)

// viewMode represents the current view mode of the TUI.
type viewMode int

const (
	viewModeChat viewMode = iota
	viewModeSessionList
	viewModeCreateSession
	viewModeProviderSelect
	viewModeSkillSelect
)

// ChatModel represents the state of the chat TUI.
type ChatModel struct {
	client               ai.Client
	clientProvider       string                                              // The provider that client sends to; empty when unknown.
	clientFactory        func(*schema.AtmosConfiguration) (ai.Client, error) // Creates clients on a provider switch; ai.NewClient when nil.
	atmosConfig          *schema.AtmosConfiguration                          // Configuration for recreating clients when switching providers
	manager              *session.Manager
	sess                 *session.Session
	executor             *tools.Executor
	memoryMgr            *instructions.Manager
	messages             []ChatMessage
	viewport             viewport.Model
	textarea             textarea.Model
	spinner              spinner.Model
	isLoading            bool
	width                int
	height               int
	ready                bool
	currentView          viewMode
	availableSessions    []*session.Session
	selectedSessionIndex int
	sessionListError     string
	createForm           createSessionForm
	deleteConfirm        bool                  // Whether we're in delete confirmation state
	deleteSessionID      string                // ID of session to delete
	renameMode           bool                  // Whether we're in rename mode
	renameSessionID      string                // ID of session to rename
	renameInput          textinput.Model       // Text input for new session name
	sessionFilter        string                // Current provider filter ("all" or a provider name)
	messageHistory       []string              // History of user messages for navigation
	historyIndex         int                   // Current position in history (-1 = not navigating)
	historyBuffer        string                // Temporary buffer for current input when navigating
	selectedProviderIdx  int                   // Selected provider index in provider selection
	program              *tea.Program          // Reference to the tea program for sending messages from callbacks
	markdownRenderer     *glamour.TermRenderer // Cached markdown renderer for performance
	renderedMessages     []string              // Cache of rendered messages to avoid re-rendering
	cancelFunc           context.CancelFunc    // Function to cancel ongoing AI request
	isCancelling         bool                  // Whether we're in the process of cancelling
	cumulativeUsage      aiTypes.Usage         // Cumulative token usage for the session
	lastUsage            *aiTypes.Usage        // Usage from the last AI response
	maxHistoryMessages   int                   // Maximum conversation messages to keep in history (0 = unlimited)
	maxHistoryTokens     int                   // Maximum tokens in conversation history (0 = unlimited)
	skillRegistry        *skills.Registry      // Registry of available skills
	currentSkill         *skills.Skill         // Currently active skill
	selectedSkillIdx     int                   // Selected skill index in skill selection UI
	skillsMissing        bool                  // True when no skill is installed or configured and the fallback skill is used
	loadingText          string                // Text to display next to spinner
	turnSteps            []turnStep            // Steps (AI calls + tool executions) in the current turn
}

// ChatMessage represents a single message in the chat.
type ChatMessage struct {
	Role     string // "user" or "assistant"
	Content  string
	Time     time.Time
	Provider string // The AI provider that generated this message (for assistant messages)

	// The save of the message to session storage. Saving is asynchronous, so copies of the
	// message share it. It is nil for a message that is never stored.
	save *messageSave
}

// messageSave is the asynchronous save of a chat message to session storage.
type messageSave struct {
	done chan struct{} // Closed when the save succeeded or failed.
	id   int64         // The message's storage ID, or 0 when the save failed. Set before done is closed.
}

// newMessageSave returns a save that is in progress.
func newMessageSave() *messageSave {
	return &messageSave{done: make(chan struct{})}
}

// savedMessage returns the finished save of a message loaded from session storage.
func savedMessage(id int64) *messageSave {
	save := newMessageSave()
	save.finish(id)
	return save
}

// finish ends the save with the message's storage ID, or 0 when it failed.
func (s *messageSave) finish(id int64) {
	s.id = id
	close(s.done)
}

// storageID returns the message's storage ID, or 0 when it is not stored (yet).
func (s *messageSave) storageID() int64 {
	if s == nil {
		return 0
	}
	select {
	case <-s.done:
		return s.id
	default:
		return 0
	}
}

// waitForSaves waits until every save of the conversation's messages succeeded or failed, or until
// ctx is done. Each save has its own short timeout.
func waitForSaves(ctx context.Context, conversation []ChatMessage) {
	for _, msg := range conversation {
		if msg.save == nil {
			continue
		}
		select {
		case <-msg.save.done:
		case <-ctx.Done():
			return
		}
	}
}

// ChatModelParams holds the parameters for creating a new ChatModel.
type ChatModelParams struct {
	Client      ai.Client
	AtmosConfig *schema.AtmosConfiguration
	Manager     *session.Manager
	Session     *session.Session
	Executor    *tools.Executor
	MemoryMgr   *instructions.Manager
}

// NewChatModel creates a new chat model with the provided parameters.
func NewChatModel(p ChatModelParams) (*ChatModel, error) {
	// Backwards-compatible alias.
	client := p.Client
	atmosConfig := p.AtmosConfig
	manager := p.Manager
	sess := p.Session
	executor := p.Executor
	memoryMgr := p.MemoryMgr
	if client == nil {
		return nil, errUtils.ErrAIClientNil
	}

	renderer := initMarkdownRenderer(atmosConfig)
	skillState, err := initSkills(atmosConfig)
	if err != nil {
		return nil, err
	}

	maxHistoryMessages, maxHistoryTokens := getHistoryLimits(atmosConfig)

	model := &ChatModel{
		client:               client,
		atmosConfig:          atmosConfig,
		manager:              manager,
		sess:                 sess,
		executor:             executor,
		memoryMgr:            memoryMgr,
		messages:             make([]ChatMessage, 0),
		viewport:             initViewport(),
		textarea:             initTextarea(),
		spinner:              initSpinner(),
		isLoading:            false,
		currentView:          viewModeChat,
		availableSessions:    make([]*session.Session, 0),
		selectedSessionIndex: 0,
		createForm:           newCreateSessionForm(),
		messageHistory:       make([]string, 0),
		historyIndex:         -1,
		markdownRenderer:     renderer,
		renderedMessages:     make([]string, 0),
		maxHistoryMessages:   maxHistoryMessages,
		maxHistoryTokens:     maxHistoryTokens,
		skillRegistry:        skillState.registry,
		currentSkill:         skillState.current,
		skillsMissing:        skillState.missing,
		loadingText:          "AI is thinking...",
	}

	if atmosConfig != nil {
		model.clientProvider = atmosConfig.AI.DefaultProvider
	}

	registerCompactionCallback(model, manager)
	if err := model.configureProviderApproval(client); err != nil {
		return nil, fmt.Errorf("failed to configure provider approvals: %w", err)
	}

	// Load existing messages from session if available.
	if manager != nil && sess != nil {
		if loadErr := model.loadSessionMessages(); loadErr != nil {
			log.Debugf("Failed to load session messages: %v", loadErr)
		}
		model.notifyProviderMismatch()
	}

	// A resumed session keeps the skill it was using, as when switching sessions in the TUI.
	model.restoreSkillFromSession(sess)

	return model, nil
}

// initViewport creates a new viewport with default dimensions.
func initViewport() viewport.Model {
	vp := viewport.New(DefaultViewportWidth, DefaultViewportHeight)
	vp.SetContent("")
	return vp
}

// initTextarea creates a new textarea with default settings.
func initTextarea() textarea.Model {
	ta := textarea.New()
	// Keep this short: the full shortcut list (Enter/Ctrl+J/Ctrl+C included) is always
	// visible on the help line below the box, so repeating it here is just noise.
	ta.Placeholder = "Type your message..."
	ta.Focus()
	ta.ShowLineNumbers = false
	ta.CharLimit = 0 // No character limit.
	// A real border frames the box on all sides; a repeated per-line prompt glyph would
	// just double up on the border's own left edge.
	ta.Prompt = ""

	borderColor := lipgloss.Color(theme.GetBorderColor())
	mutedColor := lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)
	muted := theme.GetCurrentStyles().Muted

	// Base wraps the whole rendered textarea (not per-line), so a border here renders as
	// one connected box instead of the library's bare per-line prompt glyph.
	// Clear CursorLine's default background too — it otherwise renders the placeholder as
	// a fully-inverted block spanning the textarea's width.
	ta.FocusedStyle.Base = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(borderColor).Padding(0, 1)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Placeholder = muted

	ta.BlurredStyle.Base = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(mutedColor).Padding(0, 1)
	ta.BlurredStyle.CursorLine = lipgloss.NewStyle()
	ta.BlurredStyle.Placeholder = muted

	return ta
}

// initSpinner creates a new spinner with default styling.
func initSpinner() spinner.Model {
	s := ui.NewSpinner()

	return s
}

// buildGlamourOptions returns glamour rendering options built from Atmos' own theme,
// instead of glamour.WithAutoStyle(). AutoStyle probes the terminal for a dark background
// over an OSC round-trip and silently falls back to its colorless "notty" style when that
// probe fails or stdout isn't detected as a TTY — which happens in wrapped/embedded
// terminals even though the rest of this TUI's plain lipgloss colors render just fine.
// This mirrors the approach pkg/ui/formatter.go already uses for the CLI's other markdown
// output.
func buildGlamourOptions(width int, atmosConfig *schema.AtmosConfiguration) []glamour.TermRendererOption {
	opts := []glamour.TermRendererOption{
		glamour.WithWordWrap(width),
		glamour.WithColorProfile(lipgloss.ColorProfile()),
		glamour.WithEmoji(),
	}

	themeName := ""
	if atmosConfig != nil {
		themeName = atmosConfig.Settings.Terminal.Theme
	}
	if glamourStyle, err := theme.GetGlamourStyleForTheme(themeName); err == nil {
		opts = append(opts, glamour.WithStylesFromJSONBytes(glamourStyle))
	} else {
		log.Debugf("Failed to build theme-aware glamour style, falling back to auto style: %v", err)
		opts = append(opts, glamour.WithAutoStyle())
	}

	return opts
}

// initMarkdownRenderer creates a cached markdown renderer.
func initMarkdownRenderer(atmosConfig *schema.AtmosConfiguration) *glamour.TermRenderer {
	renderer, err := glamour.NewTermRenderer(buildGlamourOptions(DefaultViewportWidth-4, atmosConfig)...)
	if err != nil {
		log.Debugf("Failed to create cached markdown renderer: %v", err)
		return nil
	}
	return renderer
}

// getHistoryLimits returns the max history messages and tokens from configuration.
func getHistoryLimits(atmosConfig *schema.AtmosConfiguration) (int, int) {
	if atmosConfig == nil {
		return 0, 0
	}
	return atmosConfig.AI.MaxHistoryMessages, atmosConfig.AI.MaxHistoryTokens
}

// chatSkillState is the skill setup of a new chat model.
type chatSkillState struct {
	registry *skills.Registry
	current  *skills.Skill
	missing  bool // True when no skill was loaded and the fallback skill is used.
}

// initSkills loads the skill registry and determines the current skill.
func initSkills(atmosConfig *schema.AtmosConfiguration) (chatSkillState, error) {
	var loader skills.SkillLoader
	installer, installerErr := marketplace.NewInstaller(version.Version)
	if installerErr == nil {
		loader = installer
	}

	skillRegistry, err := skills.LoadSkills(atmosConfig, loader)
	if err != nil {
		return chatSkillState{}, fmt.Errorf("failed to load skills: %w", err)
	}

	missing := len(skillRegistry.List()) == 0
	currentSkill := resolveCurrentSkill(atmosConfig, skillRegistry)

	return chatSkillState{registry: skillRegistry, current: currentSkill, missing: missing}, nil
}

// resolveCurrentSkill determines which skill should be active.
func resolveCurrentSkill(atmosConfig *schema.AtmosConfiguration, registry *skills.Registry) *skills.Skill {
	// Try the configured default skill.
	defaultSkillName := skills.GetDefaultSkill(atmosConfig)
	if defaultSkillName != "" {
		if skill, err := registry.Get(defaultSkillName); err == nil {
			return skill
		}
	}

	// Pick the first available skill from the registry.
	allSkills := registry.List()
	if len(allSkills) > 0 {
		return allSkills[0]
	}

	// Registry is completely empty, use the fallback skill.
	fallback := skills.NewFallbackSkill()
	_ = registry.Register(fallback)
	return fallback
}

// registerCompactionCallback sets up the compaction status callback on the session manager.
func registerCompactionCallback(model *ChatModel, manager *session.Manager) {
	if manager == nil {
		return
	}

	manager.SetCompactStatusCallback(func(status session.CompactStatus) {
		if model.program != nil {
			model.program.Send(compactStatusMsg{
				stage:        status.Stage,
				messageCount: status.MessageCount,
				savings:      status.EstimatedSavings,
				err:          status.Error,
			})
		}
	})
}

// loadSessionMessages loads existing messages from the session.
func (m *ChatModel) loadSessionMessages() error {
	if m.manager == nil || m.sess == nil {
		return nil
	}

	ctx := context.Background()
	sessionMessages, err := m.manager.GetMessages(ctx, m.sess.ID, 0)
	if err != nil {
		return fmt.Errorf("failed to get session messages: %w", err)
	}

	// Convert session messages to chat messages and populate history.
	// Use the session's provider for historical messages.
	sessionProvider := ""
	if m.sess != nil {
		sessionProvider = m.sess.Provider
	}

	for _, msg := range sessionMessages {
		// Tag user and assistant messages with the session's provider, as addMessage does, so
		// the resumed conversation is sent to the provider in full.
		provider := ""
		if msg.Role != roleSystem {
			provider = sessionProvider
		}

		m.messages = append(m.messages, ChatMessage{
			Role:     msg.Role,
			Content:  msg.Content,
			Time:     msg.CreatedAt,
			Provider: provider,
			save:     savedMessage(msg.ID),
		})
		// Add user messages to history for navigation
		if msg.Role == roleUser {
			m.messageHistory = append(m.messageHistory, msg.Content)
		}
	}

	return nil
}

// switchProviderAsync initiates an asynchronous provider switch to avoid blocking the UI.
// PERFORMANCE: Creating AI clients can take 1-3 seconds, so we do it async.
func (m *ChatModel) switchProviderAsync(provider string) tea.Cmd {
	return func() tea.Msg {
		providerConfig, newClient, err := m.newProviderClient(provider)
		return providerSwitchedMsg{
			provider:       provider,
			providerConfig: providerConfig,
			newClient:      newClient,
			err:            err,
		}
	}
}

// newProviderClient creates a client for provider. The client is built from a copy of the
// configuration with provider as the default, so concurrent switches never share or modify
// the chat's configuration from a background command; the caller makes provider the default
// on the UI goroutine once the switch succeeds. The provider's settings are returned too;
// they are nil when atmos.yaml lists the provider without settings.
// PERFORMANCE: creating a client can take 1-3 seconds, so callers run this asynchronously.
func (m *ChatModel) newProviderClient(provider string) (*schema.AIProviderConfig, ai.Client, error) {
	if m.atmosConfig == nil {
		return nil, nil, errUtils.ErrAIConfigNil
	}

	// Get provider-specific configuration to validate it exists.
	providerConfig, err := ai.GetProviderConfig(m.atmosConfig, provider)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot switch to provider %s: %w", provider, err)
	}

	// Create new client with the provider as the default.
	switchConfig := *m.atmosConfig
	switchConfig.AI.DefaultProvider = provider
	factory := m.clientFactory
	if factory == nil {
		factory = ai.NewClient
	}
	newClient, err := factory(&switchConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create new client for provider %s: %w", provider, err)
	}
	return providerConfig, newClient, nil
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

// notifyProviderMismatch tells the user when the chat continues a session with another provider
// than the session's, because that one is not available. The messages of the session stay
// visible, but are not sent to the other provider.
func (m *ChatModel) notifyProviderMismatch() {
	if m.sess == nil || m.sess.Provider == "" || m.sess.Provider == m.getCurrentProvider() {
		return
	}
	m.addMessage(roleSystem, fmt.Sprintf("This session was using %s, which is not available. You are now using %s. The earlier messages are not sent to it.",
		m.sess.Provider, m.getCurrentProvider()))
}

// providerModel returns the model a provider switch uses: the model set in the provider's
// settings, or the new client's own default when the settings are omitted or set no model.
func providerModel(providerConfig *schema.AIProviderConfig, client ai.Client) string {
	if providerConfig != nil && providerConfig.Model != "" {
		return providerConfig.Model
	}
	if client != nil {
		return client.GetModel()
	}
	return ""
}

func (m *ChatModel) addMessage(role, content string) {
	// Capture the current provider for all non-system messages.
	// This ensures complete conversation isolation when switching providers.
	provider := ""
	if role != roleSystem {
		provider = m.getCurrentProvider()
	}

	message := ChatMessage{
		Role:     role,
		Content:  content,
		Time:     time.Now(),
		Provider: provider,
	}
	saveMessage := m.manager != nil && m.sess != nil && role != roleSystem
	if saveMessage {
		message.save = newMessageSave()
	}
	m.messages = append(m.messages, message)

	// Save message to session if available.
	// IMPORTANT: This runs asynchronously to prevent UI freezes during database writes.
	// Database operations can take 3-5 seconds depending on disk speed and load.
	if saveMessage {
		// Capture values before goroutine to avoid race conditions.
		manager := m.manager
		sessionID := m.sess.ID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			id, err := manager.SaveMessage(ctx, sessionID, role, content)
			if err != nil {
				log.Debugf("Failed to save message to session: %v", err)
			}
			message.save.finish(id)
		}()
	}
}
