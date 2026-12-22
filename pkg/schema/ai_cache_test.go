package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAICacheSettings_BlockDefaults(t *testing.T) {
	t.Parallel()

	off, on := false, true
	tests := []struct {
		name                    string
		settings                *AICacheSettings
		wantSystemPrompt        bool
		wantProjectInstructions bool
	}{
		{name: "nil settings cache both", settings: nil, wantSystemPrompt: true, wantProjectInstructions: true},
		{name: "empty block caches both", settings: &AICacheSettings{}, wantSystemPrompt: true, wantProjectInstructions: true},
		{name: "disabled caches nothing", settings: &AICacheSettings{Enabled: &off, CacheSystemPrompt: &on}, wantSystemPrompt: false, wantProjectInstructions: false},
		{name: "only system prompt off", settings: &AICacheSettings{CacheSystemPrompt: &off}, wantSystemPrompt: false, wantProjectInstructions: true},
		{name: "only project instructions off", settings: &AICacheSettings{CacheProjectInstructions: &off}, wantSystemPrompt: true, wantProjectInstructions: false},
		{name: "both explicitly on", settings: &AICacheSettings{CacheSystemPrompt: &on, CacheProjectInstructions: &on}, wantSystemPrompt: true, wantProjectInstructions: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.wantSystemPrompt, tt.settings.CachesSystemPrompt())
			assert.Equal(t, tt.wantProjectInstructions, tt.settings.CachesProjectInstructions())
		})
	}
}
