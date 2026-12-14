package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
)

// TestExecuteMCPExport_PreservesEnvKeyCase verifies env keys keep their spelling from
// atmos.yaml through export, including names that differ only in case.
func TestExecuteMCPExport_PreservesEnvKeyCase(t *testing.T) {
	isolateUserDirs(t)
	tempDir := writeMinimalAtmosYAMLForExport(t, `    demo:
      command: demo-server
      env:
        TOKEN_MODE: upper
        token_mode: lower
        MixedCase: mixed
`)

	outputPath := filepath.Join(tempDir, "exported.mcp.json")
	require.NoError(t, executeMCPExport(newExportTestCmd(t, outputPath), nil))

	data, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	var parsed mcpclient.MCPJSONConfig
	require.NoError(t, json.Unmarshal(data, &parsed))

	env := parsed.MCPServers["demo"].Env
	assert.Equal(t, map[string]string{
		"TOKEN_MODE": "upper",
		"token_mode": "lower",
		"MixedCase":  "mixed",
	}, env)
}

// TestExecuteMCPExport_ClearTextSecretStillExported verifies export keeps writing the resolved
// value (the client needs it) and completes when a value looks like a secret; the warning is
// shown on the UI channel.
func TestExecuteMCPExport_ClearTextSecretStillExported(t *testing.T) {
	isolateUserDirs(t)
	tempDir := writeMinimalAtmosYAMLForExport(t, `    demo:
      command: demo-server
      env:
        API_KEY: abc123
`)

	outputPath := filepath.Join(tempDir, "exported.mcp.json")
	require.NoError(t, executeMCPExport(newExportTestCmd(t, outputPath), nil))

	data, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"API_KEY": "abc123"`)
}

func TestWarnClearTextSecrets(t *testing.T) {
	stderr := setupCapturedUI(t)

	warnClearTextSecrets("out.json", nil)
	assert.Empty(t, stderr.String(), "no warning without secrets")

	warnClearTextSecrets("out.json", &mcpclient.MCPJSONConfig{MCPServers: map[string]mcpclient.MCPJSONServer{
		"demo": {Env: map[string]string{"API_KEY": "abc123", "AWS_REGION": "us-east-1"}},
	}})
	out := stripANSI(stderr.String())
	assert.Contains(t, out, "out.json")
	assert.Contains(t, out, "demo env API_KEY")
	assert.NotContains(t, out, "AWS_REGION")
	assert.NotContains(t, out, "abc123", "the warning never prints the value itself")
}
