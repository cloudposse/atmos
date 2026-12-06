package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestNewClient_UsesConfiguredBaseURL(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		assert.Contains(t, r.URL.Path, "/chat/completions")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test","object":"chat.completion","created":0,"model":"gpt-test",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello from proxy"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	t.Cleanup(server.Close)

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"openai": {ApiKey: "test-key", BaseURL: server.URL},
			},
		},
	}

	client, err := NewClient(atmosConfig)
	require.NoError(t, err)

	text, err := client.SendMessage(context.Background(), "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello from proxy", text)
	assert.Equal(t, int32(1), hits.Load())
}

func TestNewClient_RejectsInsecureBaseURL(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"openai": {ApiKey: "test-key", BaseURL: "http://proxy.example.com"},
			},
		},
	}

	_, err := NewClient(atmosConfig)
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureBaseURL)
}

func TestNewClient_RejectsCleartextRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://gateway.example.invalid/redirected", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"openai": {ApiKey: "test-key", BaseURL: server.URL},
			},
		},
	}

	client, err := NewClient(atmosConfig)
	require.NoError(t, err)

	_, err = client.SendMessage(context.Background(), "hello")
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureRedirect)
}
