package anthropic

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

func TestNewSimpleClient_UsesConfiguredBaseURL(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		assert.Contains(t, r.URL.Path, "/messages")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"msg_test","type":"message","role":"assistant","model":"claude-test",
			"content":[{"type":"text","text":"hello from proxy"}],
			"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}
		}`))
	}))
	t.Cleanup(server.Close)

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"anthropic": {ApiKey: "test-key", BaseURL: server.URL},
			},
		},
	}

	client, err := NewSimpleClient(atmosConfig)
	require.NoError(t, err)

	text, err := client.SendMessage(context.Background(), "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello from proxy", text)
	assert.Equal(t, int32(1), hits.Load())
}

func TestNewSimpleClient_RejectsInsecureBaseURL(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"anthropic": {ApiKey: "test-key", BaseURL: "http://proxy.example.com"},
			},
		},
	}

	_, err := NewSimpleClient(atmosConfig)
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureBaseURL)
}

func TestNewSimpleClient_RejectsCleartextRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://gateway.example.invalid/redirected", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"anthropic": {ApiKey: "test-key", BaseURL: server.URL},
			},
		},
	}

	client, err := NewSimpleClient(atmosConfig)
	require.NoError(t, err)

	_, err = client.SendMessage(context.Background(), "hello")
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureRedirect)
}
