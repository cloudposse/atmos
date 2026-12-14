package azureopenai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func azureTestConfig(baseURL, apiVersion string) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:         true,
			DefaultProvider: ProviderName,
			Providers: map[string]*schema.AIProviderConfig{
				ProviderName: {
					Model:      "my-deployment",
					ApiKey:     "test-key",
					BaseURL:    baseURL,
					APIVersion: apiVersion,
				},
			},
		},
	}
}

func TestResolveAPIVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		atmosConfig *schema.AtmosConfiguration
		want        string
	}{
		{name: "configured version", atmosConfig: azureTestConfig("https://x.openai.azure.com", "2025-04-01-preview"), want: "2025-04-01-preview"},
		{name: "omitted version uses default", atmosConfig: azureTestConfig("https://x.openai.azure.com", ""), want: DefaultAPIVersion},
		{name: "no provider config uses default", atmosConfig: &schema.AtmosConfiguration{}, want: DefaultAPIVersion},
		{name: "nil config uses default", atmosConfig: nil, want: DefaultAPIVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, resolveAPIVersion(tt.atmosConfig))
		})
	}
}

// TestNewClient_SendsConfiguredAPIVersion checks that the configured api_version reaches Azure
// as the api-version query parameter.
func TestNewClient_SendsConfiguredAPIVersion(t *testing.T) {
	t.Parallel()

	var gotQuery, gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("api-version")
		gotHeader = r.Header.Get("api-version")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(createMockChatCompletionResponse("ok", "stop"))
	}))
	defer server.Close()

	client, err := NewClient(azureTestConfig(server.URL, "2025-04-01-preview"))
	require.NoError(t, err)
	assert.Equal(t, "2025-04-01-preview", client.GetAPIVersion())

	response, err := client.SendMessage(context.Background(), "hello")
	require.NoError(t, err)
	assert.Equal(t, "ok", response)
	assert.Equal(t, "2025-04-01-preview", gotQuery)
	assert.Equal(t, "2025-04-01-preview", gotHeader)
}
