package tui

import (
	"sort"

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
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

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
