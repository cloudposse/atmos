package schema

// AISettings contains configuration for AI assistant.
type AISettings struct {
	Enabled            bool                         `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	DefaultProvider    string                       `yaml:"default_provider,omitempty" json:"default_provider,omitempty" mapstructure:"default_provider"` // Default provider. If empty or "auto", Atmos auto-detects an installed CLI provider (claude-code, codex-cli, copilot-cli, gemini-cli) on PATH, then falls back to anthropic
	DefaultSkill       string                       `yaml:"default_skill,omitempty" json:"default_skill,omitempty" mapstructure:"default_skill"`          // Default skill (defaults to "general")
	Providers          map[string]*AIProviderConfig `yaml:"providers,omitempty" json:"providers,omitempty" mapstructure:"providers"`                      // Per-provider configurations
	Skills             map[string]*AISkillConfig    `yaml:"skills,omitempty" json:"skills,omitempty" mapstructure:"skills"`                               // Custom skill configurations
	SendContext        bool                         `yaml:"send_context,omitempty" json:"send_context,omitempty" mapstructure:"send_context"`             // Send stack configurations with each `atmos ai ask` question (ATMOS_AI_SEND_CONTEXT overrides it). Secrets are masked before sending
	PromptOnSend       bool                         `yaml:"prompt_on_send,omitempty" json:"prompt_on_send,omitempty" mapstructure:"prompt_on_send"`       // Ask for confirmation before stack configurations are sent. Without an interactive terminal nothing is sent
	TimeoutSeconds     int                          `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty" mapstructure:"timeout_seconds"`
	MaxToolIterations  int                          `yaml:"max_tool_iterations,omitempty" json:"max_tool_iterations,omitempty" mapstructure:"max_tool_iterations"`
	MaxContextFiles    int                          `yaml:"max_context_files,omitempty" json:"max_context_files,omitempty" mapstructure:"max_context_files"`
	MaxContextLines    int                          `yaml:"max_context_lines,omitempty" json:"max_context_lines,omitempty" mapstructure:"max_context_lines"`
	MaxHistoryMessages int                          `yaml:"max_history_messages,omitempty" json:"max_history_messages,omitempty" mapstructure:"max_history_messages"` // Maximum conversation messages to keep in history (0 = unlimited)
	MaxHistoryTokens   int                          `yaml:"max_history_tokens,omitempty" json:"max_history_tokens,omitempty" mapstructure:"max_history_tokens"`       // Maximum tokens in conversation history (0 = unlimited). If both max_history_messages and max_history_tokens are set, whichever limit is hit first is applied
	Sessions           AISessionSettings            `yaml:"sessions,omitempty" json:"sessions,omitempty" mapstructure:"sessions"`
	Tools              AIToolSettings               `yaml:"tools,omitempty" json:"tools,omitempty" mapstructure:"tools"`
	Instructions       AIInstructionsSettings       `yaml:"instructions,omitempty" json:"instructions,omitempty" mapstructure:"instructions"`
	WebSearch          AIWebSearchSettings          `yaml:"web_search,omitempty" json:"web_search,omitempty" mapstructure:"web_search"`
	Context            AIContextSettings            `yaml:"context,omitempty" json:"context,omitempty" mapstructure:"context"`
	// Security settings have been moved to AWS.Security (see aws.go).
}

// AIProviderConfig contains configuration for a specific AI provider.
type AIProviderConfig struct {
	Model     string           `yaml:"model,omitempty" json:"model,omitempty" mapstructure:"model"`
	ApiKey    string           `yaml:"api_key,omitempty" json:"api_key,omitempty" mapstructure:"api_key"` // API key for the provider, typically supplied with the !env YAML function.
	MaxTokens int              `yaml:"max_tokens,omitempty" json:"max_tokens,omitempty" mapstructure:"max_tokens"`
	BaseURL   string           `yaml:"base_url,omitempty" json:"base_url,omitempty" mapstructure:"base_url"` // For Ollama or custom endpoints
	Cache     *AICacheSettings `yaml:"cache,omitempty" json:"cache,omitempty" mapstructure:"cache"`          // Token caching settings

	// APIVersion is the Azure OpenAI REST API version (for example `2025-04-01-preview`). Used only by the
	// azureopenai provider; when omitted, the provider's default version is used.
	APIVersion string `yaml:"api_version,omitempty" json:"api_version,omitempty" mapstructure:"api_version"`

	// CLI provider fields (for claude-code, codex-cli, copilot-cli, gemini-cli).
	Binary       string   `yaml:"binary,omitempty" json:"binary,omitempty" mapstructure:"binary"`
	MaxTurns     int      `yaml:"max_turns,omitempty" json:"max_turns,omitempty" mapstructure:"max_turns"`
	MaxBudgetUSD float64  `yaml:"max_budget_usd,omitempty" json:"max_budget_usd,omitempty" mapstructure:"max_budget_usd"`
	AllowedTools []string `yaml:"allowed_tools,omitempty" json:"allowed_tools,omitempty" mapstructure:"allowed_tools"`
	FullAuto     bool     `yaml:"full_auto,omitempty" json:"full_auto,omitempty" mapstructure:"full_auto"`
}

// AICacheSettings contains token caching configuration.
type AICacheSettings struct {
	Enabled                  *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`                                                          // Enable token caching (default: true when omitted)
	CacheSystemPrompt        *bool `yaml:"cache_system_prompt,omitempty" json:"cache_system_prompt,omitempty" mapstructure:"cache_system_prompt"`                      // Cache system prompt (Anthropic and Bedrock, default: true when omitted)
	CacheProjectInstructions *bool `yaml:"cache_project_instructions,omitempty" json:"cache_project_instructions,omitempty" mapstructure:"cache_project_instructions"` // Cache ATMOS.md content (Anthropic and Bedrock, default: true when omitted)
}

// IsEnabled reports whether token caching is enabled.
// A nil receiver or an omitted `enabled` value means enabled; only an explicit `false` disables caching.
func (c *AICacheSettings) IsEnabled() bool {
	return c == nil || c.Enabled == nil || *c.Enabled
}

// CachesSystemPrompt reports whether the system prompt is cached. It is false when caching is
// disabled; otherwise an omitted `cache_system_prompt` means true.
func (c *AICacheSettings) CachesSystemPrompt() bool {
	if !c.IsEnabled() {
		return false
	}
	return c == nil || c.CacheSystemPrompt == nil || *c.CacheSystemPrompt
}

// CachesProjectInstructions reports whether the ATMOS.md content is cached. It is false when
// caching is disabled; otherwise an omitted `cache_project_instructions` means true.
func (c *AICacheSettings) CachesProjectInstructions() bool {
	if !c.IsEnabled() {
		return false
	}
	return c == nil || c.CacheProjectInstructions == nil || *c.CacheProjectInstructions
}

// AISessionSettings contains session management configuration.
type AISessionSettings struct {
	Enabled     bool                `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	Path        string              `yaml:"path,omitempty" json:"path,omitempty" mapstructure:"path"` // Storage path
	MaxSessions int                 `yaml:"max_sessions,omitempty" json:"max_sessions,omitempty" mapstructure:"max_sessions"`
	AutoCompact AIAutoCompactConfig `yaml:"auto_compact,omitempty" json:"auto_compact,omitempty" mapstructure:"auto_compact"`
}

// AIAutoCompactConfig contains auto-compact configuration for session history.
type AIAutoCompactConfig struct {
	Enabled            bool    `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	TriggerThreshold   float64 `yaml:"trigger_threshold,omitempty" json:"trigger_threshold,omitempty" mapstructure:"trigger_threshold"`
	CompactRatio       float64 `yaml:"compact_ratio,omitempty" json:"compact_ratio,omitempty" mapstructure:"compact_ratio"`
	PreserveRecent     int     `yaml:"preserve_recent,omitempty" json:"preserve_recent,omitempty" mapstructure:"preserve_recent"`
	UseAISummary       bool    `yaml:"use_ai_summary,omitempty" json:"use_ai_summary,omitempty" mapstructure:"use_ai_summary"`
	ShowSummaryMarkers bool    `yaml:"show_summary_markers,omitempty" json:"show_summary_markers,omitempty" mapstructure:"show_summary_markers"`
}

// AIToolSettings contains tool execution configuration.
type AIToolSettings struct {
	// Enabled gates whether atmos ai chat/ask/exec initialize the tool subsystem at all.
	// It does NOT gate the MCP server (`atmos mcp start`) — mcp.enabled is that command's
	// own, sufficient opt-in, and tools are always registered for MCP regardless of this flag.
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	// Mode selects how tool execution is approved: `require_confirmation` (default) prompts
	// for tools that need approval, `allow` never prompts but still honors `blocked`, and
	// `yolo` bypasses every check including `blocked`. When set, it takes precedence over the
	// deprecated `require_confirmation` and `yolo_mode` settings. The value is case-insensitive
	// and surrounding whitespace is ignored, so the schema pattern accepts any letter case.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty" mapstructure:"mode" jsonschema:"pattern=^\\s*(|[Rr][Ee][Qq][Uu][Ii][Rr][Ee]_[Cc][Oo][Nn][Ff][Ii][Rr][Mm][Aa][Tt][Ii][Oo][Nn]|[Aa][Ll][Ll][Oo][Ww]|[Yy][Oo][Ll][Oo])\\s*$"`
	// Deprecated: use `mode` instead (`mode: allow` replaces `require_confirmation: false`).
	// Ignored when `mode` is set.
	RequireConfirmation *bool `yaml:"require_confirmation,omitempty" json:"require_confirmation,omitempty" mapstructure:"require_confirmation" jsonschema_extras:"deprecated=true,x-atmos-replacement=ai.tools.mode"`
	// Allowed, when non-empty, restricts which tools are registered/exposed at all (by name
	// pattern) AND auto-approves them (no confirmation prompt). Empty/unset means all tools
	// are registered, subject to normal confirmation rules.
	Allowed []string `yaml:"allowed,omitempty" json:"allowed,omitempty" mapstructure:"allowed"`
	// Restricted lists tools (already in the allowed set) that always require confirmation.
	Restricted []string `yaml:"restricted,omitempty" json:"restricted,omitempty" mapstructure:"restricted"`
	// Blocked lists tools that are always denied outright.
	Blocked []string `yaml:"blocked,omitempty" json:"blocked,omitempty" mapstructure:"blocked"`
	// Deprecated: use `mode: yolo` instead. Ignored when `mode` is set.
	YOLOMode bool `yaml:"yolo_mode,omitempty" json:"yolo_mode,omitempty" mapstructure:"yolo_mode" jsonschema_extras:"deprecated=true,x-atmos-replacement=ai.tools.mode"`
}

// AIInstructionsSettings contains project instructions configuration.
type AIInstructionsSettings struct {
	Enabled  bool   `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	FilePath string `yaml:"file,omitempty" json:"file,omitempty" mapstructure:"file"` // Path to ATMOS.md
}

// AIWebSearchSettings contains web search configuration.
type AIWebSearchSettings struct {
	Enabled         bool   `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
	GoogleAPIKey    string `yaml:"google_api_key,omitempty" json:"google_api_key,omitempty" mapstructure:"google_api_key"`          // For Google Custom Search
	GoogleCSEID     string `yaml:"google_cse_id,omitempty" json:"google_cse_id,omitempty" mapstructure:"google_cse_id"`             // Google Custom Search Engine ID
	GoogleBaseURL   string `yaml:"google_base_url,omitempty" json:"google_base_url,omitempty" mapstructure:"google_base_url"`       // Custom Search JSON API URL (default: https://www.googleapis.com/customsearch/v1)
	KeenableAPIKey  string `yaml:"keenable_api_key,omitempty" json:"keenable_api_key,omitempty" mapstructure:"keenable_api_key"`    // For Keenable Web Search API
	KeenableBaseURL string `yaml:"keenable_base_url,omitempty" json:"keenable_base_url,omitempty" mapstructure:"keenable_base_url"` // Keenable Search API URL (default: https://api.keenable.ai/v1/search)
	MaxResults      int    `yaml:"max_results,omitempty" json:"max_results,omitempty" mapstructure:"max_results"`                   // Maximum results to return
}

// AIContextSettings contains automatic context discovery configuration.
type AIContextSettings struct {
	Enabled         bool     `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`                               // Enable automatic context loading
	AutoInclude     []string `yaml:"auto_include,omitempty" json:"auto_include,omitempty" mapstructure:"auto_include"`                // Glob patterns for files to auto-include
	Exclude         []string `yaml:"exclude,omitempty" json:"exclude,omitempty" mapstructure:"exclude"`                               // Glob patterns for files to exclude
	MaxFiles        int      `yaml:"max_files,omitempty" json:"max_files,omitempty" mapstructure:"max_files"`                         // Maximum number of files to include (default: 100)
	MaxSizeMB       int      `yaml:"max_size_mb,omitempty" json:"max_size_mb,omitempty" mapstructure:"max_size_mb"`                   // Maximum total size in MB (default: 10)
	FollowGitignore bool     `yaml:"follow_gitignore,omitempty" json:"follow_gitignore,omitempty" mapstructure:"follow_gitignore"`    // Respect .gitignore files (default: true)
	ShowFiles       bool     `yaml:"show_files,omitempty" json:"show_files,omitempty" mapstructure:"show_files"`                      // Show list of included files in UI (default: false)
	CacheEnabled    bool     `yaml:"cache_enabled,omitempty" json:"cache_enabled,omitempty" mapstructure:"cache_enabled"`             // Cache discovered files (default: true)
	CacheTTL        int      `yaml:"cache_ttl_seconds,omitempty" json:"cache_ttl_seconds,omitempty" mapstructure:"cache_ttl_seconds"` // Cache TTL in seconds (default: 300)
}

// AISkillConfig contains configuration for a custom AI skill.
// Skills follow the Agent Skills open standard (https://agentskills.io).
type AISkillConfig struct {
	Source          string   `yaml:"source,omitempty" json:"source,omitempty" mapstructure:"source"`
	Ref             SkillRef `yaml:"ref,omitempty" json:"ref,omitempty,omitzero" mapstructure:"ref"`
	Kind            string   `yaml:"kind,omitempty" json:"kind,omitempty" mapstructure:"kind"`
	Subpath         string   `yaml:"subpath,omitempty" json:"subpath,omitempty" mapstructure:"subpath"`
	Plugins         []string `yaml:"plugins,omitempty" json:"plugins,omitempty" mapstructure:"plugins"`
	Include         []string `yaml:"include,omitempty" json:"include,omitempty" mapstructure:"include"`
	Exclude         []string `yaml:"exclude,omitempty" json:"exclude,omitempty" mapstructure:"exclude"`
	Clients         []string `yaml:"clients,omitempty" json:"clients,omitempty" mapstructure:"clients"`
	Scope           string   `yaml:"scope,omitempty" json:"scope,omitempty" mapstructure:"scope"`
	DisplayName     string   `yaml:"display_name,omitempty" json:"display_name,omitempty" mapstructure:"display_name"`             // User-facing name
	Description     string   `yaml:"description,omitempty" json:"description,omitempty" mapstructure:"description"`                // What this skill does
	SystemPrompt    string   `yaml:"system_prompt,omitempty" json:"system_prompt,omitempty" mapstructure:"system_prompt"`          // Specialized instructions
	AllowedTools    []string `yaml:"allowed_tools,omitempty" json:"allowed_tools,omitempty" mapstructure:"allowed_tools"`          // Tool names this skill can use (empty = all tools)
	RestrictedTools []string `yaml:"restricted_tools,omitempty" json:"restricted_tools,omitempty" mapstructure:"restricted_tools"` // Tools requiring extra confirmation
	Category        string   `yaml:"category,omitempty" json:"category,omitempty" mapstructure:"category"`                         // "analysis", "refactor", "security", etc.
}
