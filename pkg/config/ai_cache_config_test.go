package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	configschema "github.com/cloudposse/atmos/pkg/config/schema"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestInitCliConfig_AIProviderCacheSettings checks the documented nested `cache` block under
// ai.providers.<name> is decoded from atmos.yaml, and that leaving it out keeps Cache nil so the
// Anthropic and Bedrock providers fall back to their defaults (caching on).
func TestInitCliConfig_AIProviderCacheSettings(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		yaml     string
		want     *schema.AICacheSettings
	}{
		{
			name:     "no cache block leaves Cache nil",
			provider: "anthropic",
			yaml: `
ai:
  enabled: true
  providers:
    anthropic:
      model: claude-sonnet-4-6
`,
			want: nil,
		},
		{
			name:     "nested cache block with selective settings",
			provider: "anthropic",
			yaml: `
ai:
  enabled: true
  providers:
    anthropic:
      model: claude-sonnet-4-6
      cache:
        enabled: true
        cache_system_prompt: true
        cache_project_instructions: false
`,
			want: &schema.AICacheSettings{Enabled: boolPtr(true), CacheSystemPrompt: boolPtr(true), CacheProjectInstructions: boolPtr(false)},
		},
		{
			name:     "nested cache block omitting enabled decodes to nil",
			provider: "anthropic",
			yaml: `
ai:
  enabled: true
  providers:
    anthropic:
      model: claude-sonnet-4-6
      cache:
        cache_system_prompt: true
`,
			want: &schema.AICacheSettings{CacheSystemPrompt: boolPtr(true)},
		},
		{
			name:     "nested cache block disabling only the system prompt keeps the other block unset",
			provider: "anthropic",
			yaml: `
ai:
  enabled: true
  providers:
    anthropic:
      model: claude-sonnet-4-6
      cache:
        cache_system_prompt: false
`,
			want: &schema.AICacheSettings{CacheSystemPrompt: boolPtr(false)},
		},
		{
			name:     "nested cache block disabled",
			provider: "bedrock",
			yaml: `
ai:
  enabled: true
  providers:
    bedrock:
      model: global.anthropic.claude-sonnet-5
      cache:
        enabled: false
`,
			want: &schema.AICacheSettings{Enabled: boolPtr(false)},
		},
		{
			name:     "nested cache block for bedrock caching both blocks",
			provider: "bedrock",
			yaml: `
ai:
  enabled: true
  providers:
    bedrock:
      model: global.anthropic.claude-sonnet-5
      cache:
        enabled: true
        cache_system_prompt: true
        cache_project_instructions: true
`,
			want: &schema.AICacheSettings{Enabled: boolPtr(true), CacheSystemPrompt: boolPtr(true), CacheProjectInstructions: boolPtr(true)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: .\n"+tt.yaml), 0o644))
			t.Chdir(dir)

			atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)

			require.NoError(t, err)
			providerConfig := atmosConfig.AI.Providers[tt.provider]
			require.NotNil(t, providerConfig)
			assert.Equal(t, tt.want, providerConfig.Cache)
		})
	}
}

// boolPtr returns a pointer to b.
func boolPtr(b bool) *bool { return &b }

// TestMCPResolvedValues verifies the configuration records which MCP env and header values YAML
// functions produced, through imports and overrides, and that the values themselves are unchanged.
func TestMCPResolvedValues(t *testing.T) {
	setupTestAdapters()
	t.Cleanup(ResetImportAdapterRegistry)
	dir := t.TempDir()
	t.Setenv("ATMOS_TEST_MCP_VALUE", "$hunter")
	t.Setenv("ATMOS_TEST_MCP_PLAIN", "plain")
	files := map[string]string{
		"base.yaml": `mcp:
  servers:
    local:
      command: demo
      env:
        INHERITED: !env ATMOS_TEST_MCP_VALUE
        BECOMES_REFERENCE: !env ATMOS_TEST_MCP_VALUE
        BECOMES_RESOLVED: $hunter
        becomes_resolved: $hunter
`,
		"atmos.yaml": `import: [base.yaml]
mcp:
  servers:
    local:
      env:
        BECOMES_REFERENCE: $hunter
        BECOMES_RESOLVED: !env ATMOS_TEST_MCP_VALUE
        FROM_EXEC: !exec echo '$hunter'
        FROM_FILE: !include.raw secret.txt
        LITERAL: !literal $hunter
        PLAIN: !env ATMOS_TEST_MCP_PLAIN
    remote:
      url: https://example.com/mcp
      headers:
        Authorization: !env ATMOS_TEST_MCP_VALUE
        Cookie: $hunter
      description: !env ATMOS_TEST_MCP_VALUE
lsp:
  servers:
    other:
      command: demo
      initialization_options:
        env:
          token: !env ATMOS_TEST_MCP_VALUE
`,
		"secret.txt": "$hunter",
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}

	cfg := loadConfigViaMergeConfig(t, dir)
	servers := cfg.MCP.Servers
	local, remote := servers["local"], servers["remote"]
	assert.Equal(t, map[string]string{
		"INHERITED": "$hunter", "BECOMES_REFERENCE": "$hunter", "BECOMES_RESOLVED": "$hunter", "becomes_resolved": "$hunter",
		"FROM_EXEC": "$hunter", "FROM_FILE": "$hunter", "LITERAL": "$hunter", "PLAIN": "plain",
	}, local.Env)
	assert.Equal(t, map[string]bool{"INHERITED": true, "BECOMES_RESOLVED": true, "FROM_EXEC": true, "FROM_FILE": true}, local.ResolvedEnv)
	assert.Equal(t, "$hunter", remote.Description, "only env and header values are marked")
	assert.Len(t, remote.ResolvedHeaders, 1)
	for name, value := range remote.Headers {
		assert.Equal(t, "$hunter", value)
		assert.Equal(t, strings.EqualFold(name, "Authorization"), remote.ResolvedHeaders[name], name)
	}
	assert.Len(t, remote.Headers, 2)

	require.NotNil(t, cfg.LSP.Servers["other"])
	assert.Equal(t, map[string]any{"env": map[string]any{"token": "$hunter"}}, cfg.LSP.Servers["other"].InitializationOptions,
		"values outside mcp.servers are not marked")
}

// TestMCPResolvedValues_FromMaps verifies that names keep their case and values are recorded as
// resolved when `!exec` returns a map, at every level that can hold env or header values.
func TestMCPResolvedValues_FromMaps(t *testing.T) {
	const env = `{"DB_PASSWORD":"$hunter","db_password":"$other","Plain":"plain","PORT":5432}`
	wantEnv := map[string]string{"DB_PASSWORD": "$hunter", "db_password": "$other", "Plain": "plain", "PORT": "5432"}
	wantResolved := map[string]bool{"DB_PASSWORD": true, "db_password": true}
	base := "mcp:\n  servers:\n    demo:\n      command: demo\n"
	tests := map[string]string{
		"env":     base + "      env: !exec echo '" + env + "'\n",
		"server":  "mcp:\n  servers:\n    demo: !exec echo '{\"command\":\"demo\",\"env\":" + env + "}'\n",
		"servers": "mcp:\n  servers: !exec echo '{\"demo\":{\"command\":\"demo\",\"env\":" + env + "}}'\n",
		"mcp":     "mcp: !exec echo '{\"servers\":{\"demo\":{\"command\":\"demo\",\"env\":" + env + "}}}'\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			server := loadMCPServers(t, map[string]string{"atmos.yaml": content})["demo"]
			assert.Equal(t, "demo", server.Command)
			assert.Equal(t, wantEnv, server.Env)
			assert.Equal(t, wantResolved, server.ResolvedEnv)
		})
	}

	t.Run("headers", func(t *testing.T) {
		server := loadMCPServers(t, map[string]string{
			"atmos.yaml": `mcp:
  servers:
    demo:
      url: https://example.com/mcp
      headers: !exec echo '{"Authorization":"$hunter","Accept":"text"}'
`,
		})["demo"]
		assert.Len(t, server.Headers, 2)
		assert.Len(t, server.ResolvedHeaders, 1)
		for name, value := range server.Headers {
			isAuth := strings.EqualFold(name, "Authorization")
			assert.Equal(t, map[bool]string{true: "$hunter", false: "text"}[isAuth], value, name)
			assert.Equal(t, isAuth, server.ResolvedHeaders[name], name)
		}
	})

	t.Run("over imported env", func(t *testing.T) {
		server := loadMCPServers(t, map[string]string{
			"base.yaml":  base + "      env:\n        TOKEN: imported\n",
			"atmos.yaml": "import: [base.yaml]\nmcp:\n  servers:\n    demo:\n      env: !exec echo '" + env + "'\n",
		})["demo"]
		for name, value := range wantEnv {
			assert.Equal(t, value, server.Env[name], name)
		}
		assert.Equal(t, wantResolved, server.ResolvedEnv)
	})

	t.Run("included references stay references", func(t *testing.T) {
		server := loadMCPServers(t, map[string]string{
			"atmos.yaml": base + "      env: !include env.yaml\n",
			"env.yaml":   "DB_PASSWORD: $DB_PASSWORD\n",
		})["demo"]
		assert.Equal(t, map[string]string{"DB_PASSWORD": "$DB_PASSWORD"}, server.Env)
		assert.Empty(t, server.ResolvedEnv, "the file holds configuration text, so this is a reference")
	})

	t.Run("server named env", func(t *testing.T) {
		server := loadMCPServers(t, map[string]string{
			"atmos.yaml": `mcp:
  servers:
    env: !exec echo '{"command":"$hunter","description":"demo"}'
`,
		})["env"]
		assert.Equal(t, "$hunter", server.Command, "fields of a server named env are not env values")
		assert.Equal(t, "demo", server.Description)
	})
}

// loadMCPServers writes files to a temporary directory and returns the MCP servers that atmos.yaml configures.
func loadMCPServers(t *testing.T, files map[string]string) map[string]schema.MCPServerConfig {
	t.Helper()
	setupTestAdapters()
	t.Cleanup(ResetImportAdapterRegistry)
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return loadConfigViaMergeConfig(t, dir).MCP.Servers
}

// TestAIToolsModeSchemaIsCaseInsensitive checks that the schema accepts ai.tools.mode in any letter
// case, as Atmos does at runtime, and still rejects unknown modes.
func TestAIToolsModeSchemaIsCaseInsensitive(t *testing.T) {
	root, err := configschema.RepoRoot()
	require.NoError(t, err)
	generated, err := configschema.Generate()
	require.NoError(t, err)
	committed, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(configschema.EmbeddedPath)))
	require.NoError(t, err)

	for name, raw := range map[string][]byte{"generated": generated, "committed": committed} {
		t.Run(name, func(t *testing.T) {
			compiler := stjsonschema.NewCompiler()
			require.NoError(t, compiler.AddResource("atmos-config.json", bytes.NewReader(raw)))
			compiled, err := compiler.Compile("atmos-config.json#/$defs/AIToolSettings/properties/mode")
			require.NoError(t, err)

			for _, mode := range []any{"", "allow", "Allow", "YOLO", "require_confirmation", "Require_Confirmation", " allow ", nil} {
				assert.NoError(t, compiled.Validate(mode), "mode: %#v", mode)
			}
			for _, mode := range []any{"bogus", "allowed", "yolo_mode"} {
				assert.Error(t, compiled.Validate(mode), "mode: %#v", mode)
			}
		})
	}
}
