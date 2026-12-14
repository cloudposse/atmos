package client

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpconfig "github.com/cloudposse/atmos/pkg/mcp/config"
	mcpinstall "github.com/cloudposse/atmos/pkg/mcp/install"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAddCmd_Registration(t *testing.T) {
	assert.Equal(t, "add [preset-name|url|command] [flags]", addCmd.Use)
	assert.NotEmpty(t, addCmd.Short)
	assert.NotEmpty(t, addCmd.Long)
	assert.NotNil(t, addCmd.RunE)

	for _, name := range []string{"name", "transport", "env", "header", "description", "identity", "timeout", "auto-start", "install", "yes", "force"} {
		assert.NotNil(t, addCmd.Flags().Lookup(name), "expected %s flag", name)
	}
}

// TestResolveAddInputs covers the add pipeline's input resolution: parsing a URL
// target into a server config and resolving the file to edit via ResolveServerFile.
func TestResolveAddInputs(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "atmos.yaml")
	require.NoError(t, os.WriteFile(root, []byte("base_path: \"./\"\n"), 0o600))

	wd, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(wd) })
	require.NoError(t, os.Chdir(dir))

	cmd := &cobra.Command{}
	cmd.Flags().StringSlice("config", nil, "")

	inputs, err := resolveAddInputs(cmd, []string{"https://mcp.example.com/demo"}, viper.New(), &schema.AtmosConfiguration{})
	require.NoError(t, err)
	assert.Equal(t, "https://mcp.example.com/demo", inputs.Target)
	assert.Equal(t, "demo", inputs.Name)
	assert.Equal(t, schema.MCPTransportHTTP, inputs.ServerCfg.Type)
	assert.Equal(t, "https://mcp.example.com/demo", inputs.ServerCfg.URL)

	wantRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	gotFile, err := filepath.EvalSymlinks(inputs.File)
	require.NoError(t, err)
	assert.Equal(t, wantRoot, gotFile, "a new server with no fragment resolves to the root atmos.yaml")
}

// TestResolveAddInputs_DefaultsToSelf covers the no-argument path, which defaults
// to the built-in self preset and emits the one-line note.
func TestResolveAddInputs_DefaultsToSelf(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: \"./\"\n"), 0o600))

	wd, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(wd) })
	require.NoError(t, os.Chdir(dir))

	cmd := &cobra.Command{}
	cmd.Flags().StringSlice("config", nil, "")

	inputs, err := resolveAddInputs(cmd, nil, viper.New(), &schema.AtmosConfiguration{})
	require.NoError(t, err)
	assert.Equal(t, mcpconfig.PresetSelf, inputs.Target)
	assert.NotEmpty(t, inputs.Name)
}

func TestResolveAddTarget(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantTarget    string
		wantDefaulted bool
	}{
		{name: "no args defaults to self preset", args: nil, wantTarget: mcpconfig.PresetSelf, wantDefaulted: true},
		{name: "explicit target is used as-is", args: []string{"atmos-pro"}, wantTarget: "atmos-pro", wantDefaulted: false},
		{name: "explicit url", args: []string{"https://mcp.example.com/mcp"}, wantTarget: "https://mcp.example.com/mcp", wantDefaulted: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, defaulted := resolveAddTarget(tt.args)
			assert.Equal(t, tt.wantTarget, target)
			assert.Equal(t, tt.wantDefaulted, defaulted)
		})
	}
}

func TestConfirmAddOverwrite(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "atmos.yaml")
	require.NoError(t, os.WriteFile(file, []byte("mcp:\n  servers:\n    existing:\n      command: a\n"), 0o600))

	t.Run("force bypasses prompt for existing entry", func(t *testing.T) {
		proceed, err := confirmAddOverwrite(file, "existing", false, true)
		require.NoError(t, err)
		assert.True(t, proceed)
	})

	t.Run("yes bypasses prompt for existing entry", func(t *testing.T) {
		proceed, err := confirmAddOverwrite(file, "existing", true, false)
		require.NoError(t, err)
		assert.True(t, proceed)
	})

	t.Run("new name never prompts", func(t *testing.T) {
		proceed, err := confirmAddOverwrite(file, "brand-new", false, false)
		require.NoError(t, err)
		assert.True(t, proceed)
	})
}

func TestEnsureMCPEnabledForPreset(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().StringSlice("config", nil, "")

	t.Run("non-preset target is a no-op", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{}
		err := ensureMCPEnabledForPreset(cmd, atmosConfig, "https://mcp.example.com/mcp", true)
		require.NoError(t, err)
	})

	t.Run("atmos-pro preset doesn't require mcp.enabled", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{}
		err := ensureMCPEnabledForPreset(cmd, atmosConfig, mcpconfig.PresetAtmosPro, true)
		require.NoError(t, err)
	})

	t.Run("self preset already enabled is a no-op", func(t *testing.T) {
		enabled := true
		atmosConfig := &schema.AtmosConfiguration{
			MCP: schema.MCPSettings{Enabled: &enabled},
		}
		err := ensureMCPEnabledForPreset(cmd, atmosConfig, mcpconfig.PresetSelf, true)
		require.NoError(t, err)
	})

	t.Run("self preset disabled and yes=true hard-errors without mutating", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{}
		err := ensureMCPEnabledForPreset(cmd, atmosConfig, mcpconfig.PresetSelf, true)
		require.Error(t, err)
		assert.False(t, atmosConfig.MCP.IsEnabled())
	})
}

func TestInstallAfterAdd_NoClientsDetectedSkipsWithoutError(t *testing.T) {
	base := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: base}

	err := installAfterAdd(atmosConfig, "atmos", &schema.MCPServerConfig{Command: "atmos", Args: []string{"mcp", "start"}}, true, false)
	require.NoError(t, err, "no detected clients must not be an error")
}

func TestInstallAfterAdd_InstallsIntoDetectedClient(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, ".cursor"), 0o755))
	atmosConfig := &schema.AtmosConfiguration{BasePath: base}

	err := installAfterAdd(atmosConfig, "atmos", &schema.MCPServerConfig{Command: "atmos", Args: []string{"mcp", "start"}}, true, false)
	require.NoError(t, err)

	target, err := mcpinstall.ResolveTarget(base, "", mcpinstall.ScopeProject, mcpinstall.ClientCursor)
	require.NoError(t, err)
	data, err := os.ReadFile(target.Path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "atmos")
}

// TestAddCmd_AutoStartFlagDeprecated verifies the deprecated --auto-start flag is still
// accepted (so existing scripts keep working) but hidden from help.
func TestAddCmd_AutoStartFlagDeprecated(t *testing.T) {
	flag := addCmd.Flags().Lookup(autoStartFlag)
	require.NotNil(t, flag)
	assert.True(t, flag.Hidden, "--auto-start must be hidden from help")

	stderr := setupCapturedUI(t)
	cmd := &cobra.Command{}
	cmd.Flags().Bool(autoStartFlag, false, "")

	warnDeprecatedAddFlags(cmd)
	warnDeprecatedAddFlags(nil)
	assert.Empty(t, stderr.String(), "no warning when the flag is not passed")

	require.NoError(t, cmd.Flags().Set(autoStartFlag, "true"))
	warnDeprecatedAddFlags(cmd)
	assert.Contains(t, stripANSI(stderr.String()), "--auto-start is deprecated")
}

// TestResolveAddInputs_TransportIsStored verifies --transport is written to the server type
// and a transport that does not fit the target is rejected.
func TestResolveAddInputs_TransportIsStored(t *testing.T) {
	isolateUserDirs(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: \"./\"\n"), 0o600))
	t.Chdir(dir)

	cmd := &cobra.Command{}
	cmd.Flags().StringSlice("config", nil, "")

	v := viper.New()
	v.Set("transport", schema.MCPTransportStdio)
	v.Set(autoStartFlag, true)
	inputs, err := resolveAddInputs(cmd, []string{"uvx my-server"}, v, &schema.AtmosConfiguration{})
	require.NoError(t, err)
	assert.Equal(t, schema.MCPTransportStdio, inputs.ServerCfg.Type)
	assert.Equal(t, "uvx", inputs.ServerCfg.Command)
	assert.False(t, inputs.ServerCfg.AutoStart, "the deprecated --auto-start flag is not written")

	v.Set("transport", schema.MCPTransportHTTP)
	_, err = resolveAddInputs(cmd, []string{"uvx my-server"}, v, &schema.AtmosConfiguration{})
	require.Error(t, err, "http transport needs a URL target")
}
