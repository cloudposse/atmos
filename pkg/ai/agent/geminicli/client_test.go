package geminicli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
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
	fmt.Println(`{"response":"ok"}`)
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
					Binary: "/usr/local/bin/gemini",
					Model:  "gemini-2.5-flash",
				},
			},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	assert.Equal(t, "/usr/local/bin/gemini", client.binaryPath)
	assert.Equal(t, "gemini-2.5-flash", client.model)
}

func TestNewClient_MCPServers_NotCaptured_WhenEmpty(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: "/usr/local/bin/gemini"}},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	assert.Nil(t, client.mcpServers)
}

func TestNewClient_MCPServers_Captured_WhenConfigured(t *testing.T) {
	// Change to temp dir so writeMCPSettingsInCwd doesn't pollute the package dir.
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(origDir) }()

	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: "/usr/local/bin/gemini"}},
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

	// A client that never sends a prompt leaves the settings alone.
	settingsFile := filepath.Join(tmpDir, ".gemini", "settings.json")
	assert.NoFileExists(t, settingsFile)

	// Verify settings.json is created in cwd for a call.
	require.NoError(t, client.installMCPSettings())
	defer client.restoreSettings()
	data, err := os.ReadFile(settingsFile)
	require.NoError(t, err)

	var settings geminiSettings
	require.NoError(t, json.Unmarshal(data, &settings))
	assert.Contains(t, settings.MCPServers, "aws-docs")
}

func TestParseResponse_ValidJSON(t *testing.T) {
	input := `{"session_id": "abc123", "response": "The VPC is configured correctly."}`
	result, err := parseResponse([]byte(input))
	require.NoError(t, err)
	assert.Equal(t, "The VPC is configured correctly.", result)
}

func TestParseResponse_PlainText(t *testing.T) {
	result, err := parseResponse([]byte("Plain text from gemini"))
	require.NoError(t, err)
	assert.Equal(t, "Plain text from gemini", result)
}

func TestParseResponse_Empty(t *testing.T) {
	_, err := parseResponse([]byte(""))
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderParseResponse)
}

func TestSendMessageWithTools_NotSupported(t *testing.T) {
	client := &Client{binaryPath: "gemini"}
	_, err := client.SendMessageWithTools(context.Background(), "test", nil)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderToolsNotSupported)
}

func TestGetModel(t *testing.T) {
	client := &Client{model: "gemini-2.5-flash"}
	assert.Equal(t, "gemini-2.5-flash", client.GetModel())
}

func TestGetMaxTokens(t *testing.T) {
	client := &Client{}
	assert.Equal(t, 0, client.GetMaxTokens())
}

func TestProviderName(t *testing.T) {
	assert.Equal(t, "gemini-cli", ProviderName)
}

func TestWriteMCPSettingsInCwd(t *testing.T) {
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(origDir) }()

	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"test-server": {Command: "echo", Args: []string{"hello"}},
			"auth-server": {Command: "uvx", Args: []string{"pkg@latest"}, Identity: "admin"},
		},
	}

	settingsFile, err := client.writeMCPSettingsInCwd()
	require.NoError(t, err)
	defer client.restoreSettings()

	data, err := os.ReadFile(settingsFile)
	require.NoError(t, err)

	var settings geminiSettings
	require.NoError(t, json.Unmarshal(data, &settings))
	assert.Len(t, settings.MCPServers, 2)

	// auth-server should be wrapped with atmos auth exec.
	authEntry := settings.MCPServers["auth-server"]
	assert.Equal(t, "atmos", authEntry.Command)
	assert.Contains(t, authEntry.Args, "auth")
	assert.Contains(t, authEntry.Args, "-i")
	assert.Contains(t, authEntry.Args, "admin")
}

func TestWriteMCPSettingsInCwd_WithToolchainPATH(t *testing.T) {
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(origDir) }()

	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"test": {Command: "uvx", Args: []string{"pkg@latest"}, Env: map[string]string{"KEY": "val"}},
		},
		toolchainPATH: "/toolchain/bin",
	}

	settingsFile, err := client.writeMCPSettingsInCwd()
	require.NoError(t, err)
	defer client.restoreSettings()

	data, err := os.ReadFile(settingsFile)
	require.NoError(t, err)

	var settings struct {
		MCPServers map[string]mcpclient.MCPJSONServer `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal(data, &settings))
	assert.Contains(t, settings.MCPServers["test"].Env["PATH"], "/toolchain/bin")
}

func TestWriteMCPSettingsInCwd_BackupRestore(t *testing.T) {
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(origDir) }()

	// Create existing settings file.
	geminiDir := filepath.Join(tmpDir, ".gemini")
	require.NoError(t, os.MkdirAll(geminiDir, 0o700))
	originalContent := []byte(`{"existing": true}`)
	require.NoError(t, os.WriteFile(filepath.Join(geminiDir, "settings.json"), originalContent, 0o600))

	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"test": {Command: "echo", Args: []string{"hello"}},
		},
	}

	_, err := client.writeMCPSettingsInCwd()
	require.NoError(t, err)
	assert.True(t, client.settingsBackedUp)

	// Restore and verify original content is back.
	client.restoreSettings()
	restored, err := os.ReadFile(filepath.Join(geminiDir, "settings.json"))
	require.NoError(t, err)
	assert.Equal(t, originalContent, restored)
}

func TestRestoreSettings_NoBackup(t *testing.T) {
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(origDir) }()

	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"test": {Command: "echo", Args: []string{"hello"}},
		},
	}

	_, err := client.writeMCPSettingsInCwd()
	require.NoError(t, err)
	assert.False(t, client.settingsBackedUp)

	// Restore should remove the file since no backup existed.
	client.restoreSettings()
	_, err = os.Stat(filepath.Join(".gemini", "settings.json"))
	assert.True(t, os.IsNotExist(err))
}

func TestSendMessageWithToolsAndHistory_NotSupported(t *testing.T) {
	client := &Client{binaryPath: "gemini"}
	_, err := client.SendMessageWithToolsAndHistory(context.Background(), nil, nil)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderToolsNotSupported)
}

// formatMessages tests are in pkg/ai/agent/base/messages_tools_test.go (FormatMessagesAsPrompt).

// resolveToolchainPATH tests are in pkg/ai/agent/base/config_test.go (ResolveToolchainPATH).

func TestBuildArgs_Basic(t *testing.T) {
	client := &Client{}
	args := client.buildArgs("test prompt")
	assert.Contains(t, args, "--prompt")
	assert.Contains(t, args, "test prompt")
	assert.Contains(t, args, "--output-format")
	assert.Contains(t, args, "json")
	assert.Contains(t, args, "--approval-mode")
	assert.Contains(t, args, "auto_edit")
	assert.NotContains(t, args, "--allowed-mcp-server-names")
}

func TestBuildArgs_WithModel(t *testing.T) {
	client := &Client{model: "gemini-2.5-flash"}
	args := client.buildArgs("test")
	assert.Contains(t, args, "-m")
	assert.Contains(t, args, "gemini-2.5-flash")
}

func TestBuildArgs_ModelSameAsProvider(t *testing.T) {
	client := &Client{model: ProviderName}
	args := client.buildArgs("test")
	assert.NotContains(t, args, "-m")
}

func TestBuildArgs_WithMCPServers(t *testing.T) {
	client := &Client{
		mcpServers: map[string]schema.MCPServerConfig{
			"aws-billing": {Command: "uvx"},
			"aws-docs":    {Command: "uvx"},
		},
	}
	args := client.buildArgs("test")
	assert.Contains(t, args, "--allowed-mcp-server-names")
	// Server names should be sorted.
	for i, a := range args {
		if a == "--allowed-mcp-server-names" {
			assert.Equal(t, "aws-billing,aws-docs", args[i+1])
		}
	}
}

func TestFilterStderr_DeprecationWarnings(t *testing.T) {
	stderr := `(node:1234) [DEP0040] DeprecationWarning: The punycode module is deprecated.
(Use node --trace-deprecation ... to show where the warning was created)
Loaded cached credentials.
Actual error message here`
	result := filterStderr(stderr)
	assert.Equal(t, "Actual error message here", result)
}

func TestFilterStderr_YOLOMode(t *testing.T) {
	stderr := "YOLO mode enabled\nSome real error"
	result := filterStderr(stderr)
	assert.Equal(t, "Some real error", result)
}

func TestFilterStderr_AllFiltered(t *testing.T) {
	stderr := `(node:1234) DeprecationWarning: something
Loaded cached credentials.
YOLO mode enabled`
	result := filterStderr(stderr)
	assert.Empty(t, result)
}

func TestFilterStderr_EmptyInput(t *testing.T) {
	result := filterStderr("")
	assert.Empty(t, result)
}

func TestFilterStderr_MeaningfulOnly(t *testing.T) {
	stderr := "Error: authentication failed\nConnection refused"
	result := filterStderr(stderr)
	assert.Equal(t, "Error: authentication failed\nConnection refused", result)
}

func TestParseResponse_JSONWithResponseField(t *testing.T) {
	input := `{"session_id": "abc123", "response": "The VPC is configured."}`
	result, err := parseResponse([]byte(input))
	require.NoError(t, err)
	assert.Equal(t, "The VPC is configured.", result)
}

func TestParseResponse_WhitespaceOnly(t *testing.T) {
	_, err := parseResponse([]byte("   \n  \t  "))
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrCLIProviderParseResponse)
}

func TestNewClient_DefaultModel(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		AI: schema.AISettings{
			Enabled:   true,
			Providers: map[string]*schema.AIProviderConfig{ProviderName: {Binary: "/usr/local/bin/gemini"}},
		},
	}
	client, err := NewClient(atmosConfig)
	require.NoError(t, err)
	// Model defaults to provider name when no model is specified.
	assert.Equal(t, ProviderName, client.model)
}

func TestSendMessage_MCPConfigPresentOnEveryCall(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	configPath := filepath.Join(home, ".gemini", "settings.json")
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
	t.Chdir(t.TempDir())
	path := filepath.Join(".gemini", "settings.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	client := &Client{mcpServers: map[string]schema.MCPServerConfig{"aws-docs": {Command: "uvx"}}}
	write := func() error {
		_, err := client.writeMCPSettingsInCwd()
		return err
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
	original := "{\"theme\":\"mine\"}\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	require.NoError(t, write())
	blockPath(t, path)
	client.restoreSettings()

	require.NoError(t, os.RemoveAll(path))
	require.NoError(t, write())
	client.restoreSettings()

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, original, string(got))
}

func TestMCPConfig_ReadErrorLeavesPathAlone(t *testing.T) {
	client, path, write := newFailureClient(t)
	// An empty directory fails to read with an error other than not-found.
	require.NoError(t, os.Mkdir(path, 0o700))

	require.ErrorIs(t, write(), errUtils.ErrMCPConfigWriteFailed)
	client.restoreSettings()

	assert.DirExists(t, path)
}

func TestMCPConfig_FailedReinstallStaysPending(t *testing.T) {
	client, path, write := newFailureClient(t)
	require.NoError(t, write())
	client.restoreSettings()

	blockPath(t, path)
	require.Error(t, write())

	assert.True(t, client.settingsRestored, "the next call must try to install the config again")
}

// TestInstallMCPSettings_FailedWrite verifies Gemini runs without the MCP servers when they cannot be
// written before the first call, and that a failure before a later call is returned.
func TestInstallMCPSettings_FailedWrite(t *testing.T) {
	client, path, _ := newFailureClient(t)
	blockPath(t, path)
	require.NoError(t, client.installMCPSettings())

	client, path, _ = newFailureClient(t)
	require.NoError(t, client.installMCPSettings())
	client.restoreSettings()
	blockPath(t, path)
	require.ErrorIs(t, client.installMCPSettings(), errUtils.ErrMCPConfigWriteFailed)
}
