package executor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Fake credentials written into a test stack. None of them is real.
const (
	redactionTestAccessKeyID = "AKIAIOSFODNN7EXAMPLE"
	redactionTestPassword    = "hunter2-plaintext-password"
)

// newSecretStackConfig writes one stack file containing secrets and returns a config that reads it.
func newSecretStackConfig(t *testing.T) *schema.AtmosConfiguration {
	t.Helper()

	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	content := "vars:\n  region: us-east-2\n  aws_access_key_id: " + redactionTestAccessKeyID +
		"\n  password: " + redactionTestPassword + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "prod.yaml"), []byte(content), 0o600))

	return &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks:   schema.Stacks{BasePath: "stacks"},
	}
}

func TestExecute_IncludeContextRedactsSecrets(t *testing.T) {
	client := &recordingClient{}

	result := NewExecutor(client, nil, newSecretStackConfig(t)).Execute(t.Context(), Options{
		Prompt:         "what is in prod?",
		IncludeContext: true,
	})

	require.True(t, result.Success)
	require.Len(t, client.plainPrompts, 1)
	prompt := client.plainPrompts[0]
	assert.Contains(t, prompt, "region: us-east-2", "the stack context is attached")
	assert.NotContains(t, prompt, redactionTestAccessKeyID)
	assert.NotContains(t, prompt, redactionTestPassword)
}

func TestExecute_WithoutIncludeContextSendsNoStackFiles(t *testing.T) {
	client := &recordingClient{}

	result := NewExecutor(client, nil, newSecretStackConfig(t)).Execute(t.Context(), Options{
		Prompt: "what is in prod?",
	})

	require.True(t, result.Success)
	require.Len(t, client.plainPrompts, 1)
	assert.NotContains(t, client.plainPrompts[0], "region: us-east-2")
	assert.Contains(t, client.plainPrompts[0], "what is in prod?")
}
