package tui

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/agent/claudecode"
	"github.com/cloudposse/atmos/pkg/ai/agent/deepseek"
	"github.com/cloudposse/atmos/pkg/ai/agent/openrouter"
	"github.com/cloudposse/atmos/pkg/ai/agent/zai"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestProviderNames_AllRegisteredWhenNoneConfigured(t *testing.T) {
	t.Parallel()

	names := (&ChatModel{}).providerNames()

	// Every provider in the catalog is registered, including the CLI providers and the
	// OpenAI-compatible providers.
	for _, name := range providerOrder {
		assert.Contains(t, names, name)
	}
	assert.Equal(t, providerOrder[0], names[0], "display order starts with the catalog order")
	assert.Equal(t, providerOrder[len(providerOrder)-1], names[len(providerOrder)-1])
}

func TestProviderNames_OnlyConfiguredProviders(t *testing.T) {
	t.Parallel()

	model := &ChatModel{atmosConfig: &schema.AtmosConfiguration{AI: schema.AISettings{
		Providers: map[string]*schema.AIProviderConfig{
			claudecode.ProviderName: {},
			openrouter.ProviderName: {Model: "anthropic/claude-sonnet"},
			"anthropic":             {},
			"not-a-provider":        {},
		},
	}}}

	assert.Equal(t, []string{"anthropic", openrouter.ProviderName, claudecode.ProviderName}, model.providerNames(),
		"configured, registered providers in display order; unknown names are not offered")

	choices := model.getConfiguredProviders()
	require.Len(t, choices, 3)
	assert.Equal(t, claudecode.ProviderName, choices[2].Name)
	assert.Equal(t, providerCatalog[claudecode.ProviderName].Description, choices[2].Description)

	create := model.getConfiguredProvidersForCreate()
	require.Len(t, create, 3)
	assert.Equal(t, "anthropic/claude-sonnet", create[1].Model, "the configured model wins")
	assert.Equal(t, claudecode.ProviderName, create[2].Model, "a CLI provider reports its name as the model")
	assert.Equal(t, "Claude Code (CLI)", create[2].DisplayName)
}

func TestProviderNames_FallsBackWhenNoConfiguredProviderIsRegistered(t *testing.T) {
	t.Parallel()

	model := &ChatModel{atmosConfig: &schema.AtmosConfiguration{AI: schema.AISettings{
		Providers: map[string]*schema.AIProviderConfig{"not-a-provider": {}},
	}}}

	assert.Equal(t, registeredProviderNames(), model.providerNames())
}

func TestOrderProviderNames(t *testing.T) {
	t.Parallel()

	ordered := orderProviderNames([]string{"zeta-custom", zai.ProviderName, "alpha-custom", "anthropic"})

	assert.Equal(t, []string{"anthropic", zai.ProviderName, "alpha-custom", "zeta-custom"}, ordered)
}

func TestProviderMetaFor_Unknown(t *testing.T) {
	t.Parallel()

	meta := providerMetaFor("custom")

	assert.Equal(t, providerMeta{DisplayName: "custom", Description: "custom", Label: "custom", BadgeColor: defaultBadgeColor}, meta)
	assert.Equal(t, "DeepSeek", providerMetaFor(deepseek.ProviderName).Label)
}

func TestSessionFilters_IncludeSessionProviders(t *testing.T) {
	t.Parallel()

	model := &ChatModel{
		atmosConfig: &schema.AtmosConfiguration{AI: schema.AISettings{
			Providers: map[string]*schema.AIProviderConfig{"anthropic": {}, deepseek.ProviderName: {}},
		}},
		availableSessions: []*session.Session{
			{Name: "a", Provider: "anthropic"},
			{Name: "b", Provider: claudecode.ProviderName},
			{Name: "c", Provider: ""},
			nil,
		},
	}

	assert.Equal(t, []string{filterAll, "anthropic", deepseek.ProviderName, claudecode.ProviderName}, model.sessionFilters())

	model.sessionFilter = deepseek.ProviderName
	model.selectedSessionIndex = 4
	model.cycleFilter()
	assert.Equal(t, claudecode.ProviderName, model.sessionFilter, "a provider used only by a session can be filtered")
	assert.Equal(t, 0, model.selectedSessionIndex)

	model.cycleFilter()
	assert.Equal(t, filterAll, model.sessionFilter)
}

func TestProviderBadgeAndFilterName_NewProviders(t *testing.T) {
	t.Parallel()

	model := &ChatModel{}

	badge, color := model.getProviderBadge(claudecode.ProviderName)
	assert.Equal(t, "[Claude Code]", badge)
	assert.Equal(t, providerCatalog[claudecode.ProviderName].BadgeColor, color)
	assert.Equal(t, "OpenRouter", model.getFilterDisplayName(openrouter.ProviderName))
	assert.Equal(t, "All", model.getFilterDisplayName(filterAll))
}
