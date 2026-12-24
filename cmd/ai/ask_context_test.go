package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terminal"
)

// Compile-time sentinels for the schema fields these tests read.
var _ = schema.AISettings{SendContext: true, PromptOnSend: true}

// Fake credential written into the test stack. It is not real.
const askContextTestAccessKeyID = "AKIAIOSFODNN7EXAMPLE"

// newAskContextConfig writes one stack file with a secret and returns a config that reads it.
func newAskContextConfig(t *testing.T, sendContext, promptOnSend bool) *schema.AtmosConfiguration {
	t.Helper()

	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	content := "vars:\n  region: us-east-2\n  aws_access_key_id: " + askContextTestAccessKeyID + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "prod.yaml"), []byte(content), 0o600))

	return &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks:   schema.Stacks{BasePath: "stacks"},
		AI:       schema.AISettings{SendContext: sendContext, PromptOnSend: promptOnSend},
	}
}

func TestResolveStackContext_SendContextOff(t *testing.T) {
	stackContext, err := resolveStackContext(newAskContextConfig(t, false, false))

	require.NoError(t, err)
	assert.Empty(t, stackContext)
}

func TestResolveStackContext_SendsRedactedContext(t *testing.T) {
	stackContext, err := resolveStackContext(newAskContextConfig(t, true, false))

	require.NoError(t, err)
	assert.Contains(t, stackContext, "region: us-east-2")
	assert.NotContains(t, stackContext, askContextTestAccessKeyID)
}

func TestResolveStackContext_PromptOnSendWithoutTerminal(t *testing.T) {
	if terminal.New().IsTTY(terminal.Stdin) {
		t.Skipf("stdin is a TTY; the consent prompt would block")
	}

	stackContext, err := resolveStackContext(newAskContextConfig(t, true, true))

	require.NoError(t, err, "a missing terminal is reported as a warning, not a failure")
	assert.Empty(t, stackContext, "nothing is sent when consent cannot be asked")
}

func TestResolveStackContext_MissingStacksIsNotAnError(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		BasePath: t.TempDir(),
		Stacks:   schema.Stacks{BasePath: "stacks"},
		AI:       schema.AISettings{SendContext: true},
	}

	stackContext, err := resolveStackContext(atmosConfig)

	require.NoError(t, err)
	assert.Empty(t, stackContext)
}
