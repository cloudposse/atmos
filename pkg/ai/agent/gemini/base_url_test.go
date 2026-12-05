package gemini

import (
	"context"
	"testing"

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
