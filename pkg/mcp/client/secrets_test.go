package client

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	iolib "github.com/cloudposse/atmos/pkg/io"
)

func TestClearTextSecrets(t *testing.T) {
	t.Parallel()

	config := &MCPJSONConfig{MCPServers: map[string]MCPJSONServer{
		"api": {
			Env: map[string]string{
				"API_KEY":     "abc123",
				"AWS_REGION":  "us-east-1",
				"GH_TOKEN":    "${GH_TOKEN}",
				"DB_PASSWORD": "",
			},
		},
		"remote": {
			Headers: map[string]string{
				"Authorization": "Bearer abc123",
				"X-Trace":       "on",
			},
		},
		"ref-header": {
			Headers: map[string]string{"Authorization": "Bearer ${TOKEN}"},
		},
	}}

	found := ClearTextSecrets(config)
	require.Len(t, found, 2)
	assert.Equal(t, "api env API_KEY", found[0])
	assert.Equal(t, "remote header Authorization", found[1])
}

func TestClearTextSecrets_NilAndEmpty(t *testing.T) {
	t.Parallel()

	assert.Empty(t, ClearTextSecrets(nil))
	assert.Empty(t, ClearTextSecrets(&MCPJSONConfig{}))
	assert.Empty(t, ClearTextSecrets(&MCPJSONConfig{MCPServers: map[string]MCPJSONServer{
		"plain": {Env: map[string]string{"AWS_REGION": "us-east-1", "LOG_LEVEL": "debug"}},
	}}))
}

// TestClearTextSecrets_KnownSecretPattern verifies a value matching a known secret pattern is
// reported even when its name gives no hint. Not parallel: it initializes the global masker.
func TestClearTextSecrets_KnownSecretPattern(t *testing.T) {
	require.NoError(t, iolib.Initialize())

	token := "ghp_" + "Ab1Cd2Ef3Gh4Ij5Kl6Mn7Op8Qr9St0Uv1Wx2"
	require.NotEqual(t, token, iolib.MaskString(token), "precondition: the masker knows this token pattern")

	found := ClearTextSecrets(&MCPJSONConfig{MCPServers: map[string]MCPJSONServer{
		"gh": {Env: map[string]string{"UPSTREAM": token}},
	}})
	require.Len(t, found, 1)
	assert.Equal(t, "gh env UPSTREAM", found[0])
}

// TestClearTextSecrets_PatternDetectedWithMaskingDisabled verifies --mask=false does not hide a
// known secret pattern: the value is still reported before it is written to a config file.
func TestClearTextSecrets_PatternDetectedWithMaskingDisabled(t *testing.T) {
	require.NoError(t, iolib.Initialize())
	masker := iolib.GetContext().Masker()
	masker.SetEnabled(false)
	t.Cleanup(func() { masker.SetEnabled(true) })

	token := "ghp_" + "Ab1Cd2Ef3Gh4Ij5Kl6Mn7Op8Qr9St0Uv1Wx2"
	require.Equal(t, token, iolib.MaskString(token), "precondition: display masking is disabled")

	found := ClearTextSecrets(&MCPJSONConfig{MCPServers: map[string]MCPJSONServer{
		"gh": {Env: map[string]string{"UPSTREAM": token}},
	}})
	assert.Equal(t, []string{"gh env UPSTREAM"}, found)
}

func TestEnvReferencePattern(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"${TOKEN}", "$TOKEN", "Bearer ${TOKEN}", " ${A_B} "} {
		assert.True(t, envReferencePattern.MatchString(value), value)
	}
	for _, value := range []string{"abc", "Bearer abc", "${TOKEN}-suffix", "prefix${TOKEN}"} {
		assert.False(t, envReferencePattern.MatchString(value), value)
	}
}
