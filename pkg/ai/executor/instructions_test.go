package executor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

const testProjectInstructions = "Always deploy to staging first."

// instructionsConfig returns an Atmos configuration whose base path holds an ATMOS.md file.
func instructionsConfig(t *testing.T, enabled bool) *schema.AtmosConfiguration {
	t.Helper()

	basePath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(basePath, "ATMOS.md"), []byte(testProjectInstructions), 0o600))

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	atmosConfig.AI.Instructions.Enabled = enabled
	return atmosConfig
}

func TestExecuteSimple_IncludesProjectInstructions(t *testing.T) {
	t.Parallel()

	t.Run("plain provider gets them in the message", func(t *testing.T) {
		t.Parallel()

		client := &recordingClient{}
		result := NewExecutor(client, nil, instructionsConfig(t, true)).Execute(t.Context(), Options{Prompt: "how many stacks?"})

		require.True(t, result.Success)
		require.Len(t, client.plainPrompts, 1)
		assert.Contains(t, client.plainPrompts[0], testProjectInstructions)
		assert.Contains(t, client.plainPrompts[0], "GitHub-flavored Markdown")
		assert.Contains(t, client.plainPrompts[0], "---\n\nhow many stacks?")
	})

	t.Run("system prompt provider gets them in the system prompt", func(t *testing.T) {
		t.Parallel()

		client := &systemPromptClient{}
		result := NewExecutor(client, nil, instructionsConfig(t, true)).Execute(t.Context(), Options{Prompt: "how many stacks?"})

		require.True(t, result.Success)
		assert.Contains(t, client.gotSystemPrompt, testProjectInstructions)
		assert.Contains(t, client.gotSystemPrompt, "GitHub-flavored Markdown")
		require.Len(t, client.gotMessages, 1)
		assert.Equal(t, "how many stacks?", client.gotMessages[0].Content)
	})

	t.Run("instructions disabled are not sent", func(t *testing.T) {
		t.Parallel()

		client := &recordingClient{}
		result := NewExecutor(client, nil, instructionsConfig(t, false)).Execute(t.Context(), Options{Prompt: "how many stacks?"})

		require.True(t, result.Success)
		require.Len(t, client.plainPrompts, 1)
		assert.NotContains(t, client.plainPrompts[0], testProjectInstructions)
	})
}

func TestWithProjectInstructions(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "system", withProjectInstructions("system", ""))
	assert.Equal(t, "system\n\nproject", withProjectInstructions("system", "project"))
}
