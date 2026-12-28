package tui

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ai/types"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// TestChatModel_ExecuteToolCalls_LogsParameterNamesOnly verifies that the debug log names a tool and its
// parameters without their values.
func TestChatModel_ExecuteToolCalls_LogsParameterNamesOnly(t *testing.T) {
	const secret = "synthetic-secret-value"
	model, ran := newSkillScopeModel(t, nil)

	var logs bytes.Buffer
	logger := log.New()
	logger.SetOutput(&logs)
	logger.SetLevel(log.DebugLevel)
	previous := log.Default()
	log.SetDefault(logger)
	t.Cleanup(func() { log.SetDefault(previous) })

	calls := []types.ToolCall{{
		Name:  "execute_bash_command",
		ID:    "1",
		Input: map[string]interface{}{"working_dir": secret, "command": "echo " + secret},
	}}
	model.executeToolCalls(t.Context(), calls, model.toolScope())

	require.True(t, ran["execute_bash_command"])
	assert.Contains(t, logs.String(), "execute_bash_command")
	assert.Contains(t, logs.String(), "[command working_dir]")
	assert.NotContains(t, logs.String(), secret)
}
