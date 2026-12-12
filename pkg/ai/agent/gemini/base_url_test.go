package gemini

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestNewClient_PassesConfiguredBaseURLToSDK(t *testing.T) {
	var got *genai.ClientConfig
	orig := newGenaiClient
	newGenaiClient = func(_ context.Context, cc *genai.ClientConfig) (*genai.Client, error) {
		got = cc
		return &genai.Client{}, nil
	}
	t.Cleanup(func() { newGenaiClient = orig })

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"gemini": {ApiKey: "test-key", BaseURL: "https://gemini-proxy.example.com/"},
			},
		},
	}

	_, err := NewClient(context.Background(), atmosConfig)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "https://gemini-proxy.example.com/", got.HTTPOptions.BaseURL)
}

func TestNewClient_RejectsInsecureBaseURL(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				"gemini": {ApiKey: "test-key", BaseURL: "http://proxy.example.com"},
			},
		},
	}

	_, err := NewClient(context.Background(), atmosConfig)
	assert.ErrorIs(t, err, errUtils.ErrAIInsecureBaseURL)
}

func TestNewClient_UsesRedirectSafeHTTPClient(t *testing.T) {
	var got *genai.ClientConfig
	orig := newGenaiClient
	newGenaiClient = func(_ context.Context, cc *genai.ClientConfig) (*genai.Client, error) {
		got = cc
		return &genai.Client{}, nil
	}
	t.Cleanup(func() { newGenaiClient = orig })

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:        true,
			TimeoutSeconds: 7,
			Providers: map[string]*schema.AIProviderConfig{
				"gemini": {ApiKey: "test-key", BaseURL: "https://gemini-proxy.example.com/"},
			},
		},
	}

	_, err := NewClient(context.Background(), atmosConfig)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.NotNil(t, got.HTTPClient)
	require.NotNil(t, got.HTTPClient.CheckRedirect)
	assert.Equal(t, 7*time.Second, got.HTTPClient.Timeout)

	insecure, err := http.NewRequest(http.MethodGet, "http://gateway.example.com/redirected", nil)
	require.NoError(t, err)
	assert.ErrorIs(t, got.HTTPClient.CheckRedirect(insecure, nil), errUtils.ErrAIInsecureRedirect)
}
