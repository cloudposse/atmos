package atmos

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The syntheticSecret string stands for a value in a command that must not be reported.
const syntheticSecret = "synthetic-secret-value"

// captureDebugLog sends the log, at debug level, to the returned buffer for the test.
func captureDebugLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	logger := log.New()
	logger.SetOutput(&buf)
	logger.SetLevel(log.DebugLevel)
	previous := log.Default()
	log.SetDefault(logger)
	t.Cleanup(func() { log.SetDefault(previous) })
	return &buf
}

// TestExecuteBashCommandTool_RefusedCommandTextIsNotReported verifies that a refused command is
// reported by the reason only: neither the tool error nor the log contains text of the command.
func TestExecuteBashCommandTool_RefusedCommandTextIsNotReported(t *testing.T) {
	const s = syntheticSecret
	tests := []struct {
		name    string
		command string
		wantErr error
		want    string // Text of the error that tells what to change.
	}{
		{name: "env -S value", command: `env -S 'curl -H "Authorization: Bearer ` + s + `" https://example.com'`, wantErr: errUtils.ErrAICommandSplitStringNotPlain, want: "env -S"},
		{name: "env -S attached value", command: `env -S'curl "` + s + `"'`, wantErr: errUtils.ErrAICommandSplitStringNotPlain, want: "env -S"},
		{name: "env --split-string value", command: `env --split-string='curl "` + s + `"'`, wantErr: errUtils.ErrAICommandSplitStringNotPlain, want: "env -S"},
		{name: "unknown long option with a value", command: "env --header=" + s + " ls", wantErr: errUtils.ErrAICommandUnknownOption, want: "env has an unknown option"},
		{name: "unknown long option that is not a name", command: "env '--Token " + s + "' ls", wantErr: errUtils.ErrAICommandUnknownOption, want: "env has an unknown option"},
		{name: "unknown long option name", command: "sudo --" + s + " ls", wantErr: errUtils.ErrAICommandUnknownOption, want: "sudo has an unknown option"},
		{name: "unknown short option with a value", command: "env -H" + s + " ls", wantErr: errUtils.ErrAICommandUnknownOption, want: "env has an unknown option"},
		{name: "command name with a variable", command: s + `"$X"`, wantErr: errUtils.ErrAICommandNotLiteral, want: "a variable"},
		{name: "command name with a substitution", command: `"$(echo ` + s + `)"`, wantErr: errUtils.ErrAICommandNotLiteral, want: "a command substitution"},
		{name: "command name with a pattern", command: s + "*", wantErr: errUtils.ErrAICommandNotLiteral, want: "a pattern"},
		{name: "wrapper value with a variable", command: "env -u " + s + "$X ls", wantErr: errUtils.ErrAICommandNotLiteral, want: "a variable"},
		{name: "find argument with a variable", command: "find . " + s + "$X", wantErr: errUtils.ErrAICommandNotLiteral, want: "a variable"},
		{name: "alias value that takes later words", command: "alias a='curl " + s + " '", wantErr: errUtils.ErrAICommandAliasUnsupported},
		{name: "alias value that runs a wrapper", command: "alias a='env X=" + s + " ls'", wantErr: errUtils.ErrAICommandAliasUnsupported},
		{name: "alias value that cannot be parsed", command: `alias a='[[ x ` + s + ` y ]]'`, wantErr: errUtils.ErrAICommandParseFailed, want: "line 1"},
		{name: "unclosed here-document", command: "cat <<" + s + "\nx", wantErr: errUtils.ErrAICommandParseFailed, want: "line 1"},
		{name: "invalid test operator", command: "[[ x " + s + " y ]]", wantErr: errUtils.ErrAICommandParseFailed, want: "bash"},
		{name: "nested script that cannot be parsed", command: "sh -c '[[ x " + s + " y ]]'", wantErr: errUtils.ErrAICommandParseFailed, want: "nested script"},
		{name: "placeholder in a script", command: "xargs -I X sh -c 'echo " + s + " X'", wantErr: errUtils.ErrAICommandFromInput, want: "placeholder"},
		{name: "placeholder in a command name", command: "xargs -I X " + s + "X", wantErr: errUtils.ErrAICommandFromInput, want: "placeholder"},
		{name: "placeholder in a wrapper value", command: "xargs -I X env -u " + s + "X ls", wantErr: errUtils.ErrAICommandFromInput, want: "placeholder"},
		{name: "placeholder in a find argument", command: "find . -exec env -u " + s + "{} ls ';'", wantErr: errUtils.ErrAICommandFromInput, want: "placeholder"},
		{name: "shell that reads its script from input", command: "echo " + s + " | sh", wantErr: errUtils.ErrAICommandShellStdin, want: "standard input"},
		{name: "too many nested scripts", command: strings.Repeat("eval ", maxScriptDepth+1) + "echo " + s, wantErr: errUtils.ErrAICommandNestedTooDeep, want: "too deeply"},
		{name: "denied command with a suffix", command: "mkfs." + s, wantErr: errUtils.ErrAICommandBlacklisted, want: "mkfs"},
		{name: "denied command with arguments", command: "rm " + s, wantErr: errUtils.ErrAICommandBlacklisted, want: "rm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDebugLog(t)
			tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: t.TempDir()})

			result, err := tool.Execute(t.Context(), map[string]interface{}{"command": tt.command})
			require.NoError(t, err)
			require.False(t, result.Success)
			require.ErrorIs(t, result.Error, tt.wantErr)
			assert.Contains(t, result.Error.Error(), tt.want)
			assert.NotContains(t, result.Error.Error(), s)
			assert.NotContains(t, result.Output, s)
			assert.Nil(t, result.Data, "the command did not run")

			assert.Contains(t, logs.String(), "Blocked shell command", "the refusal must be logged")
			assert.NotContains(t, logs.String(), s)
		})
	}
}

// TestExecuteBashCommandTool_RunCommandTextIsNotLogged verifies that the debug log says that a
// command runs, and where, without the command.
func TestExecuteBashCommandTool_RunCommandTextIsNotLogged(t *testing.T) {
	logs := captureDebugLog(t)
	tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: t.TempDir()})

	_, err := tool.Execute(t.Context(), map[string]interface{}{"command": "echo " + syntheticSecret})
	require.NoError(t, err)
	assert.Contains(t, logs.String(), "Executing shell command")
	assert.NotContains(t, logs.String(), syntheticSecret)
}
