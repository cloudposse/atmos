package codexcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	fakeCLIConfigEnv = "_ATMOS_TEST_FAKE_CLI_CONFIG"
	fakeCLISeenEnv   = "_ATMOS_TEST_FAKE_CLI_SEEN"
)

// TestMain lets the test binary stand in for the provider CLI: it records whether
// the MCP config was on disk while it ran.
func TestMain(m *testing.M) {
	if configPath := os.Getenv(fakeCLIConfigEnv); configPath != "" {
		os.Exit(runFakeCLI(configPath, os.Getenv(fakeCLISeenEnv)))
	}
	os.Exit(m.Run())
}

func runFakeCLI(configPath, seenPath string) int {
	state := "missing\n"
	if data, err := os.ReadFile(configPath); err == nil && strings.Contains(string(data), "aws-docs") {
		state = "present\n"
	}
	seen, err := os.OpenFile(seenPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	defer seen.Close()
	if _, err := seen.WriteString(state); err != nil {
		return 1
	}
	fmt.Println("ok")
	return 0
}

func TestNewClient_Disabled(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{Enabled: false},
	}
	_, err := NewClient(atmosConfig)
	assert.ErrorIs(t, err, errUtils.ErrAIDisabledInConfiguration)
}

func TestNewClient_BinaryNotOnPath(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {}},
		},
	}
	t.Setenv("PATH", t.TempDir())

	_, err := NewClient(atmosConfig)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderBinaryNotFound)
}

func TestNewClient_CustomBinary(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled: true,
			Providers: map[string]*schema.AIProviderConfig{
				ProviderName: {
					Binary:   "/usr/local/bin/codex",
					Model:    "gpt-5.4-mini",
					FullAuto: true,
				},
			},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	assert.Equal(t, "/usr/local/bin/codex", client.binaryPath)
	assert.Equal(t, "gpt-5.4-mini", client.model)
	assert.True(t, client.fullAuto)
}

func TestNewClient_MCPServers_NotCaptured_WhenEmpty(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: "/usr/local/bin/codex"}},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	assert.Nil(t, client.mcpServers)
	assert.False(t, client.hasMCPServers)
}

func TestNewClient_MCPServers_Captured_WhenConfigured(t *testing.T) {
	// Use temp HOME to avoid touching real ~/.codex/config.toml.
	t.Setenv("HOME", t.TempDir())

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: "/usr/local/bin/codex"}},
		},
		MCP: schema.MCPSettings{
			Servers: map[string]schema.MCPServerConfig{
				"aws-docs": {Command: "uvx", Args: []string{"docs@latest"}},
			},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	assert.Len(t, client.mcpServers, 1)
	assert.True(t, client.hasMCPServers)

	// A client that never sends a prompt leaves the global config alone.
	configPath := codexConfigPath()
	assert.NoFileExists(t, configPath)

	// Verify config is written for a call and restore it.
	require.NoError(t, client.installMCPConfig())
	defer client.restoreGlobalConfig()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "[mcp_servers.aws-docs]")
	assert.Contains(t, string(data), `command = "uvx"`)
}

func TestExtractResult_JSONL_AgentMessage(t *testing.T) {
	// Actual Codex CLI output format: item.type is "agent_message" with text directly on item.
	input := `{"type":"thread.started","thread_id":"019d499a-ca7f-7ec3-af21-5860784b0a11"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Analysis complete."}}
{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":50}}`

	result, err := ExtractResult([]byte(input))
	require.NoError(t, err)
	assert.Equal(t, "Analysis complete.", result)
}

func TestExtractResult_JSONL_MessageFormat(t *testing.T) {
	// API-style format: item.type is "message" with nested content array.
	input := `{"type":"thread.started","session_id":"abc123"}
{"type":"item.completed","item":{"type":"message","content":[{"type":"text","text":"Analysis complete."}]}}
{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":50}}`

	result, err := ExtractResult([]byte(input))
	require.NoError(t, err)
	assert.Equal(t, "Analysis complete.", result)
}

func TestExtractResult_PlainText(t *testing.T) {
	result, err := ExtractResult([]byte("Plain text output"))
	require.NoError(t, err)
	assert.Equal(t, "Plain text output", result)
}

func TestExtractResult_Empty(t *testing.T) {
	_, err := ExtractResult([]byte(""))
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderParseResponse)
}

func TestSendMessageWithTools_NotSupported(t *testing.T) {
	client := &Client{binaryPath: "codex"}
	_, err := client.SendMessageWithTools(context.Background(), "test", nil)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderToolsNotSupported)
}

func TestGetModel(t *testing.T) {
	client := &Client{model: "gpt-5.4"}
	assert.Equal(t, "gpt-5.4", client.GetModel())
}

func TestGetMaxTokens(t *testing.T) {
	client := &Client{}
	assert.Equal(t, 0, client.GetMaxTokens())
}

func TestProviderName(t *testing.T) {
	assert.Equal(t, "codex-cli", ProviderName)
}

func TestWriteAndRestoreGlobalConfig(t *testing.T) {
	// Use temp HOME to avoid touching real ~/.codex/config.toml.
	t.Setenv("HOME", t.TempDir())

	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"test-srv": {Command: "echo", Args: []string{"hello"}},
		},
	}

	// Write MCP config.
	require.NoError(t, client.writeMCPToGlobalConfig())
	defer client.restoreGlobalConfig()

	configPath := codexConfigPath()
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "[mcp_servers.test-srv]")

	// Restore — no original existed, file should be removed.
	client.restoreGlobalConfig()
	_, err = os.Stat(configPath)
	assert.True(t, os.IsNotExist(err))
}

func TestWriteMCPConfigTOML(t *testing.T) {
	servers := map[string]schema.MCPServerConfig{
		"test-server": {Command: "echo", Args: []string{"hello"}},
		"auth-server": {Command: "uvx", Args: []string{"pkg@latest"}, Identity: "admin"},
	}

	tmpDir, err := writeMCPConfigTOML(servers, "")
	require.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	configFile := filepath.Join(tmpDir, ".codex", "config.toml")
	data, err := os.ReadFile(configFile)
	require.NoError(t, err)
	content := string(data)

	// Verify TOML structure.
	assert.Contains(t, content, "[mcp_servers.test-server]")
	assert.Contains(t, content, `command = "echo"`)
	// auth-server should be wrapped with atmos auth exec.
	assert.Contains(t, content, "[mcp_servers.auth-server]")
	assert.Contains(t, content, `command = "atmos"`)
}

func TestWriteMCPConfigTOML_WithToolchainPATH(t *testing.T) {
	servers := map[string]schema.MCPServerConfig{
		"test": {Command: "uvx", Args: []string{"pkg@latest"}, Env: map[string]string{"KEY": "val"}},
	}

	tmpDir, err := writeMCPConfigTOML(servers, "/toolchain/bin")
	require.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	configFile := filepath.Join(tmpDir, ".codex", "config.toml")
	data, err := os.ReadFile(configFile)
	require.NoError(t, err)
	assert.Contains(t, string(data), "/toolchain/bin")
}

func TestWriteTOMLServer(t *testing.T) {
	var buf bytes.Buffer
	srv := mcpclient.MCPJSONServer{
		Command: "uvx",
		Args:    []string{"awslabs.billing@latest"},
		Env:     map[string]string{"AWS_REGION": "us-east-1"},
	}
	writeTOMLServer(&buf, "aws-billing", srv)
	content := buf.String()

	assert.Contains(t, content, "[mcp_servers.aws-billing]")
	assert.Contains(t, content, `command = "uvx"`)
	assert.Contains(t, content, `"awslabs.billing@latest"`)
	assert.Contains(t, content, "[mcp_servers.aws-billing.env]")
	assert.Contains(t, content, `AWS_REGION = "us-east-1"`)
}

func TestWriteTOMLServer_NoEnv(t *testing.T) {
	var buf bytes.Buffer
	srv := mcpclient.MCPJSONServer{
		Command: "echo",
		Args:    []string{"hello"},
	}
	writeTOMLServer(&buf, "simple", srv)
	content := buf.String()

	assert.Contains(t, content, "[mcp_servers.simple]")
	assert.NotContains(t, content, "[mcp_servers.simple.env]")
}

func TestWriteTOMLServer_MultipleArgs(t *testing.T) {
	var buf bytes.Buffer
	srv := mcpclient.MCPJSONServer{
		Command: "atmos",
		Args:    []string{"auth", "exec", "-i", "readonly", "--", "uvx", "pkg@latest"},
	}
	writeTOMLServer(&buf, "wrapped", srv)
	content := buf.String()

	assert.Contains(t, content, `"auth"`)
	assert.Contains(t, content, `"-i"`)
	assert.Contains(t, content, `"readonly"`)
	// Verify args are comma-separated.
	assert.True(t, strings.Contains(content, ", "), "args should be comma-separated")
}

func TestSendMessageWithToolsAndHistory_NotSupported(t *testing.T) {
	client := &Client{binaryPath: "codex"}
	_, err := client.SendMessageWithToolsAndHistory(context.Background(), nil, nil)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderToolsNotSupported)
}

// formatMessages tests are in pkg/ai/agent/base/messages_tools_test.go (FormatMessagesAsPrompt).

// resolveToolchainPATH tests are in pkg/ai/agent/base/config_test.go (ResolveToolchainPATH).

func TestBuildArgs(t *testing.T) {
	const (
		fullAutoFlag = "--full-auto"
		bypassFlag   = "--dangerously-bypass-approvals-and-sandbox"
	)

	tests := []struct {
		name   string
		client Client
		want   []string
	}{
		{
			name:   "defaults keep Codex approvals and sandbox",
			client: Client{},
			want:   []string{"exec", "--json"},
		},
		{
			name:   "model is passed through",
			client: Client{model: "gpt-5.4-mini"},
			want:   []string{"exec", "--json", "-m", "gpt-5.4-mini"},
		},
		{
			name:   "provider name as model is not passed",
			client: Client{model: ProviderName},
			want:   []string{"exec", "--json"},
		},
		{
			name:   "full_auto without MCP servers uses full-auto",
			client: Client{fullAuto: true},
			want:   []string{"exec", "--json", fullAutoFlag},
		},
		{
			name:   "MCP servers alone do not bypass approvals or the sandbox",
			client: Client{hasMCPServers: true},
			want:   []string{"exec", "--json"},
		},
		{
			name:   "full_auto with MCP servers bypasses approvals so MCP tool calls run",
			client: Client{fullAuto: true, hasMCPServers: true},
			want:   []string{"exec", "--json", bypassFlag},
		},
		{
			name:   "full_auto with MCP servers and a model",
			client: Client{model: "gpt-5.4-mini", fullAuto: true, hasMCPServers: true},
			want:   []string{"exec", "--json", "-m", "gpt-5.4-mini", bypassFlag},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.client.buildArgs())
		})
	}
}

func TestCollectAtmosEnvVars(t *testing.T) {
	t.Setenv("ATMOS_PROFILE", "managers")
	t.Setenv("ATMOS_BASE_PATH", "/some/path")
	t.Setenv("NOT_ATMOS", "ignored")

	result := collectAtmosEnvVars()
	assert.Equal(t, "managers", result["ATMOS_PROFILE"])
	assert.Equal(t, "/some/path", result["ATMOS_BASE_PATH"])
	_, hasNonAtmos := result["NOT_ATMOS"]
	assert.False(t, hasNonAtmos)
}

func TestCollectAtmosEnvVars_NoAtmosVars(t *testing.T) {
	// Ensure no ATMOS_ vars are set (best effort — can't unset all).
	result := collectAtmosEnvVars()
	for k := range result {
		assert.True(t, strings.HasPrefix(k, cfg.AtmosEnvVarPrefix), "all keys should start with the canonical Atmos env-var prefix")
	}
}

func TestInjectAtmosEnvVars(t *testing.T) {
	t.Setenv("ATMOS_PROFILE", "test-profile")

	config := &mcpclient.MCPJSONConfig{
		MCPServers: map[string]mcpclient.MCPJSONServer{
			"test": {
				Command: "echo",
				Args:    []string{"hello"},
				Env:     map[string]string{"KEY": "val"},
			},
		},
	}
	injectAtmosEnvVars(config)
	assert.Equal(t, "test-profile", config.MCPServers["test"].Env["ATMOS_PROFILE"])
	// Existing keys are preserved.
	assert.Equal(t, "val", config.MCPServers["test"].Env["KEY"])
}

func TestInjectAtmosEnvVars_DoesNotOverwrite(t *testing.T) {
	t.Setenv("ATMOS_PROFILE", "from-env")

	config := &mcpclient.MCPJSONConfig{
		MCPServers: map[string]mcpclient.MCPJSONServer{
			"test": {
				Command: "echo",
				Env:     map[string]string{"ATMOS_PROFILE": "from-config"},
			},
		},
	}
	injectAtmosEnvVars(config)
	// Explicitly configured value should not be overwritten.
	assert.Equal(t, "from-config", config.MCPServers["test"].Env["ATMOS_PROFILE"])
}

func TestInjectAtmosEnvVars_NilEnv(t *testing.T) {
	t.Setenv("ATMOS_PROFILE", "test")

	config := &mcpclient.MCPJSONConfig{
		MCPServers: map[string]mcpclient.MCPJSONServer{
			"test": {Command: "echo"},
		},
	}
	injectAtmosEnvVars(config)
	assert.Equal(t, "test", config.MCPServers["test"].Env["ATMOS_PROFILE"])
}

func TestExtractTextFromEvent_AgentMessage(t *testing.T) {
	line := `{"type":"item.completed","item":{"type":"agent_message","text":"hello"}}`
	result := extractTextFromEvent([]byte(line))
	assert.Equal(t, "hello", result)
}

func TestExtractTextFromEvent_Message(t *testing.T) {
	line := `{"type":"item.completed","item":{"type":"message","content":[{"type":"text","text":"hello"}]}}`
	result := extractTextFromEvent([]byte(line))
	assert.Equal(t, "hello", result)
}

func TestExtractTextFromEvent_NonCompleted(t *testing.T) {
	line := `{"type":"turn.started"}`
	result := extractTextFromEvent([]byte(line))
	assert.Empty(t, result)
}

func TestExtractTextFromEvent_InvalidJSON(t *testing.T) {
	result := extractTextFromEvent([]byte("not json"))
	assert.Empty(t, result)
}

func TestExtractTextFromEvent_MCP_ToolCall(t *testing.T) {
	line := `{"type":"item.completed","item":{"type":"mcp_tool_call","server":"aws-docs"}}`
	result := extractTextFromEvent([]byte(line))
	assert.Empty(t, result)
}

func TestRestoreGlobalConfig_NoBackup(t *testing.T) {
	// When no backup exists, restoreGlobalConfig should remove the file.
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".codex", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o700))
	require.NoError(t, os.WriteFile(configPath, []byte("test"), 0o600))

	client := &Client{configBackedUp: false}
	// Override codexConfigPath for this test by writing directly.
	// Since restoreGlobalConfig uses codexConfigPath(), we test the real path.
	client.restoreGlobalConfig()
	// In a real test, the actual ~/.codex/config.toml path is used.
	// This test verifies the logic branch.
}

func TestSendMessage_MCPConfigPresentOnEveryCall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// The home directory is cached process-wide; drop it so codex paths use this HOME.
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	configPath := filepath.Join(home, ".codex", "config.toml")
	seen := filepath.Join(t.TempDir(), "seen")
	binary, err := os.Executable()
	require.NoError(t, err)
	t.Setenv(fakeCLIConfigEnv, configPath)
	t.Setenv(fakeCLISeenEnv, seen)

	client, err := NewClient(&schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: binary}},
		},
		MCP: schema.MCPSettings{
			Servers: map[string]schema.MCPServerConfig{"aws-docs": {Command: "uvx"}},
		},
	})
	require.NoError(t, err)

	for range 2 {
		_, err = client.SendMessage(context.Background(), "hello")
		require.NoError(t, err)
		// The file we created must not outlive the call.
		assert.NoFileExists(t, configPath)
	}

	got, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Equal(t, "present\npresent\n", string(got))
}

// newFailureClient returns a client with one MCP server, its config path, and the
// call that installs the config.
func newFailureClient(t *testing.T) (*Client, string, func() error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	path := codexConfigPath()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	client := &Client{mcpServers: map[string]schema.MCPServerConfig{"aws-docs": {Command: "uvx"}}}
	write := func() error {
		return client.writeMCPToGlobalConfig()
	}
	return client, path, write
}

// blockPath replaces path with a non-empty directory, which can be neither read,
// overwritten nor removed on any platform.
func blockPath(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.RemoveAll(path))
	require.NoError(t, os.MkdirAll(filepath.Join(path, "child"), 0o700))
}

func TestMCPConfig_FailedRestoreKeepsOriginalBackup(t *testing.T) {
	client, path, write := newFailureClient(t)
	original := "model = \"mine\"\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	require.NoError(t, write())
	blockPath(t, path)
	client.restoreGlobalConfig()

	require.NoError(t, os.RemoveAll(path))
	require.NoError(t, write())
	client.restoreGlobalConfig()

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, original, string(got))
}

func TestMCPConfig_ReadErrorLeavesPathAlone(t *testing.T) {
	client, path, write := newFailureClient(t)
	// An empty directory fails to read with an error other than not-found.
	require.NoError(t, os.Mkdir(path, 0o700))

	require.ErrorIs(t, write(), errUtils.ErrMCPConfigWriteFailed)
	client.restoreGlobalConfig()

	assert.DirExists(t, path)
}

func TestMCPConfig_FailedReinstallStaysPending(t *testing.T) {
	client, path, write := newFailureClient(t)
	require.NoError(t, write())
	client.restoreGlobalConfig()

	blockPath(t, path)
	require.Error(t, write())

	assert.True(t, client.configRestored, "the next call must try to install the config again")
}

// TestInstallMCPConfig_FailedWrite verifies Codex runs without the MCP servers when they cannot be
// written before the first call, and that a failure before a later call is returned.
func TestInstallMCPConfig_FailedWrite(t *testing.T) {
	client, path, _ := newFailureClient(t)
	client.hasMCPServers = true
	blockPath(t, path)
	require.NoError(t, client.installMCPConfig())
	assert.False(t, client.hasMCPServers)

	client, path, _ = newFailureClient(t)
	client.hasMCPServers = true
	require.NoError(t, client.installMCPConfig())
	client.restoreGlobalConfig()
	blockPath(t, path)
	require.ErrorIs(t, client.installMCPConfig(), errUtils.ErrMCPConfigWriteFailed)
	assert.True(t, client.hasMCPServers)
}
