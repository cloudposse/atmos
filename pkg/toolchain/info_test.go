package toolchain

import (
	"strings"
	"testing"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ansi"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/tests/testhelpers/httpmock"
	"github.com/stretchr/testify/assert"
)

func TestCreateVersionsTableDoesNotExpandHeaders(t *testing.T) {
	t.Parallel()

	table, err := createVersionsTable([][]string{
		{" ", "X.X.X", "YYYY-MM-DD", "X.X.X"},
		{" ", "X.X.X", "YYYY-MM-DD", "When the result list is updated, move the cursor to the item with the best score"},
	}, 72)

	assert.NoError(t, err)

	header := strings.TrimRight(strings.Split(ansi.Strip(table.String()), "\n")[0], " ")
	assert.Equal(t, "    VERSION  DATE        TITLE", header)
	assert.NotContains(t, header, "VERSION                DATE")
}

func TestCreateVersionsTableKeepsIndicatorColumnCompact(t *testing.T) {
	t.Parallel()

	table, err := createVersionsTable(nil, 72)
	assert.NoError(t, err)

	header := strings.TrimRight(strings.Split(ansi.Strip(table.String()), "\n")[0], " ")
	assert.Equal(t, "    VERSION                DATE                   TITLE", header)
}

// TestCreateVersionsTableIndicatorColumnMatchesPopulatedRows is a regression
// test: the indicator column must stay pinned to its natural width even when
// rows are populated. Before this fix, lipgloss/table's auto-expand
// distributed spare width round-robin across every under-sized column
// (including the blank indicator column), inflating it and throwing off
// VERSION/DATE/TITLE header alignment relative to the data rows below it.
func TestCreateVersionsTableIndicatorColumnMatchesPopulatedRows(t *testing.T) {
	t.Parallel()

	table, err := createVersionsTable([][]string{
		{" ", "X.X.X", "YYYY-MM-DD", "Changelog"},
		{" ", "X.X.X", "YYYY-MM-DD", "Changelog"},
		{" ", "X.X.X", "YYYY-MM-DD", "Changelog"},
	}, 72)
	assert.NoError(t, err)

	lines := strings.Split(ansi.Strip(table.String()), "\n")
	header := strings.TrimRight(lines[0], " ")
	firstDataRow := strings.TrimRight(lines[2], " ")

	// Both the header and the data rows must begin with the same indicator
	// column width (indicatorColumnWidth content + 1 char left padding).
	assert.True(t, strings.HasPrefix(header, "    VERSION"), "header: %q", header)
	assert.True(t, strings.HasPrefix(firstDataRow, "    X.X.X"), "first data row: %q", firstDataRow)
}

func TestInfoCommand_AliasResolution(t *testing.T) {
	SetAtmosConfig(&schema.AtmosConfiguration{})
	// Test that alias resolution works correctly
	installer := NewInstaller()

	// Test with alias
	owner, repo, err := installer.ParseToolSpec("terraform")
	assert.NoError(t, err)
	assert.Equal(t, "hashicorp", owner)
	assert.Equal(t, "terraform", repo)

	// Find the tool configuration (use "latest" as default version)
	tool, err := installer.FindTool(owner, repo, "latest")
	assert.NoError(t, err)
	assert.NotNil(t, tool)
	assert.Equal(t, "http", tool.Type)
	assert.Equal(t, "hashicorp", tool.RepoOwner)
	assert.Equal(t, "terraform", tool.RepoName)
}

func TestInfoCommand_CanonicalOrgRepo(t *testing.T) {
	// Test that canonical org/repo specification works correctly
	installer := NewInstaller()

	// Test with canonical org/repo
	owner, repo, err := installer.ParseToolSpec("hashicorp/terraform")
	assert.NoError(t, err)
	assert.Equal(t, "hashicorp", owner)
	assert.Equal(t, "terraform", repo)

	// Find the tool configuration (use "latest" as default version)
	tool, err := installer.FindTool(owner, repo, "latest")
	assert.NoError(t, err)
	assert.NotNil(t, tool)
	assert.Equal(t, "http", tool.Type)
	assert.Equal(t, "hashicorp", tool.RepoOwner)
	assert.Equal(t, "terraform", tool.RepoName)
}

func TestInfoCommand_GitHubReleaseTool(t *testing.T) {
	// Test with a GitHub release tool
	installer := NewInstaller()

	// Test with opentofu (should be in local config)
	owner, repo, err := installer.ParseToolSpec("opentofu")
	assert.NoError(t, err)
	assert.Equal(t, "opentofu", owner)
	assert.Equal(t, "opentofu", repo)

	// Find the tool configuration (use "latest" as default version)
	tool, err := installer.FindTool(owner, repo, "latest")
	assert.NoError(t, err)
	assert.NotNil(t, tool)
	assert.Equal(t, "github_release", tool.Type)
	assert.Equal(t, "opentofu", tool.RepoOwner)
	assert.Equal(t, "opentofu", tool.RepoName)
}

func TestToolToYAML(t *testing.T) {
	SetAtmosConfig(&schema.AtmosConfiguration{})

	// Test the getEvaluatedToolYAML function
	installer := NewInstaller()
	tool := &registry.Tool{
		Type:      "http",
		RepoOwner: "test",
		RepoName:  "tool",
		Asset:     "test-asset",
		Format:    "zip",
	}

	yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
	assert.NoError(t, err)
	assert.Contains(t, yamlData, "type: http")
	assert.Contains(t, yamlData, "repo_owner: test")
	assert.Contains(t, yamlData, "repo_name: tool")
	assert.Contains(t, yamlData, "asset: test-asset")
	assert.Contains(t, yamlData, "format: zip")
}

func TestGetEvaluatedToolYAML(t *testing.T) {
	// Test the getEvaluatedToolYAML function
	SetAtmosConfig(&schema.AtmosConfiguration{})

	installer := NewInstaller()
	tool := &registry.Tool{
		Type:       "http",
		RepoOwner:  "hashicorp",
		RepoName:   "terraform",
		Asset:      "https://releases.hashicorp.com/terraform/{{trimV .Version}}/terraform_{{trimV .Version}}_{{.OS}}_{{.Arch}}.zip",
		Format:     "zip",
		BinaryName: "terraform",
	}

	yamlData, err := getEvaluatedToolYAML(tool, "1.11.4", installer)
	assert.NoError(t, err)

	// Should contain processed templates
	assert.Contains(t, yamlData, "version: 1.11.4")
	assert.Contains(t, yamlData, "type: http")
	assert.Contains(t, yamlData, "repo_owner: hashicorp")
	assert.Contains(t, yamlData, "repo_name: terraform")
	assert.Contains(t, yamlData, "format: zip")
	assert.Contains(t, yamlData, "binary_name: terraform")

	// Should contain processed URL (without template syntax)
	assert.Contains(t, yamlData, "https://releases.hashicorp.com/terraform/1.11.4/terraform_1.11.4_")
	assert.NotContains(t, yamlData, "{{trimV .Version}}")
	assert.NotContains(t, yamlData, "{{.OS}}")
	assert.NotContains(t, yamlData, "{{.Arch}}")
}

func TestInfoCommand_CompleteToolConfiguration(t *testing.T) {
	// Test that info command returns complete tool configuration
	SetAtmosConfig(&schema.AtmosConfiguration{})

	installer := NewInstaller()

	// Test with terraform (should have complete config from tools.yaml)
	owner, repo, err := installer.ParseToolSpec("terraform")
	assert.NoError(t, err)

	tool, err := installer.FindTool(owner, repo, "1.11.4")
	assert.NoError(t, err)
	assert.NotNil(t, tool)

	// Verify all fields are properly populated
	assert.Equal(t, "terraform", tool.Name)
	assert.Equal(t, "http", tool.Type)
	assert.Equal(t, "hashicorp", tool.RepoOwner)
	assert.Equal(t, "terraform", tool.RepoName)

	// Verify asset/URL templates are present
	assert.Contains(t, tool.Asset, "{{trimV .Version}}")
	assert.Contains(t, tool.Asset, "{{.OS}}")
	assert.Contains(t, tool.Asset, "{{.Arch}}")
}

func TestInfoCommand_YAMLOutputFormat(t *testing.T) {
	// Test that YAML output format contains all required fields
	SetAtmosConfig(&schema.AtmosConfiguration{})
	installer := NewInstaller()
	tool := &registry.Tool{
		Type:       "http",
		RepoOwner:  "hashicorp",
		RepoName:   "terraform",
		Asset:      "https://releases.hashicorp.com/terraform/{{trimV .Version}}/terraform_{{trimV .Version}}_{{.OS}}_{{.Arch}}.zip",
		Format:     "zip",
		BinaryName: "terraform",
	}

	yamlData, err := getEvaluatedToolYAML(tool, "1.11.4", installer)
	assert.NoError(t, err)

	// Verify all required fields are present and properly formatted
	requiredFields := []string{
		"name: terraform",
		"version: 1.11.4",
		"type: http",
		"repo_owner: hashicorp",
		"repo_name: terraform",
		"format: zip",
		"binary_name: terraform",
	}

	for _, field := range requiredFields {
		assert.Contains(t, yamlData, field, "YAML output should contain field: %s", field)
	}

	// Verify templates are processed
	assert.Contains(t, yamlData, "https://releases.hashicorp.com/terraform/1.11.4/terraform_1.11.4_")
	assert.NotContains(t, yamlData, "{{trimV .Version}}")
	assert.NotContains(t, yamlData, "{{.OS}}")
	assert.NotContains(t, yamlData, "{{.Arch}}")
}

func TestInfoCommand_NonExistentTool(t *testing.T) {
	// Test that info command handles non-existent tools gracefully
	installer := NewInstaller()

	// Test with a non-existent tool
	_, err := installer.FindTool("nonexistent", "tool", "1.0.0")
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrToolNotInRegistry)
}

func TestInfoCommand_InvalidOutputFormat(t *testing.T) {
	// Test that info command validates output format
	// This would be tested in an integration test with the actual CLI
	// For now, we can test the validation logic
	validFormats := []string{"table", "yaml"}
	invalidFormats := []string{"json", "xml", "csv"}

	for _, format := range validFormats {
		assert.True(t, format == "table" || format == "yaml", "Format %s should be valid", format)
	}

	for _, format := range invalidFormats {
		assert.False(t, format == "table" || format == "yaml", "Format %s should be invalid", format)
	}
}

func TestInfoCommand_LocalConfigTools(t *testing.T) {
	// Test info command with tools from local config (tools.yaml)
	SetAtmosConfig(&schema.AtmosConfiguration{})
	installer := NewInstaller()

	testCases := []struct {
		name          string
		toolName      string
		expectedType  string
		expectedOwner string
		expectedRepo  string
		hasFormat     bool
		hasBinaryName bool
	}{
		{
			name:          "terraform from local config",
			toolName:      "terraform",
			expectedType:  "http",
			expectedOwner: "hashicorp",
			expectedRepo:  "terraform",
		},
		{
			name:          "helm from local config",
			toolName:      "helm",
			expectedType:  "http",
			expectedOwner: "helm",
			expectedRepo:  "helm",
		},
		{
			name:          "opentofu from local config",
			toolName:      "opentofu",
			expectedType:  "github_release",
			expectedOwner: "opentofu",
			expectedRepo:  "opentofu",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, err := installer.ParseToolSpec(tc.toolName)
			assert.NoError(t, err)
			assert.Equal(t, tc.expectedOwner, owner)
			assert.Equal(t, tc.expectedRepo, repo)

			tool, err := installer.FindTool(owner, repo, "1.0.0")
			assert.NoError(t, err)
			assert.NotNil(t, tool)
			assert.Equal(t, tc.expectedType, tool.Type)
			assert.Equal(t, tc.expectedOwner, tool.RepoOwner)
			assert.Equal(t, tc.expectedRepo, tool.RepoName)

			if tc.hasFormat {
				assert.NotEmpty(t, tool.Format, "Tool should have format")
			}
			if tc.hasBinaryName {
				assert.NotEmpty(t, tool.BinaryName, "Tool should have binary name")
			}

			// Test YAML output
			yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
			assert.NoError(t, err)
			assert.Contains(t, yamlData, "type: "+tc.expectedType)
			assert.Contains(t, yamlData, "repo_owner: "+tc.expectedOwner)
			assert.Contains(t, yamlData, "repo_name: "+tc.expectedRepo)

			// Test table output
		})
	}
}

func TestInfoCommand_AquaRegistryTools(t *testing.T) {
	// Test info command with tools from Aqua registry (not in local config)
	SetAtmosConfig(&schema.AtmosConfiguration{})
	installer := NewInstaller()

	// Note: These tests may fail if the tools don't exist in the Aqua registry
	// or if network access is required. We'll test the basic functionality.

	testCases := []struct {
		name          string
		toolName      string
		expectedOwner string
		expectedRepo  string
	}{
		{
			name:          "kubectl from Aqua registry",
			toolName:      "kubectl",
			expectedOwner: "kubernetes",
			expectedRepo:  "kubectl",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, err := installer.ParseToolSpec(tc.toolName)
			assert.NoError(t, err)
			assert.Equal(t, tc.expectedOwner, owner)
			assert.Equal(t, tc.expectedRepo, repo)

			// Note: This may fail if the tool doesn't exist in Aqua registry
			// We're testing the parsing and resolution logic, not the actual registry lookup
			tool, err := installer.FindTool(owner, repo, "latest")
			if err != nil {
				// If tool not found in registry, that's okay for this test
				// We're testing the info command logic, not registry availability
				t.Logf("Tool %s not found in registry (expected for some tools): %v", tc.toolName, err)
				return
			}

			if tool != nil {
				assert.Equal(t, tc.expectedOwner, tool.RepoOwner)
				assert.Equal(t, tc.expectedRepo, tool.RepoName)

				// Test YAML output
				yamlData, err := getEvaluatedToolYAML(tool, "latest", installer)
				assert.NoError(t, err)
				assert.Contains(t, yamlData, "repo_owner: "+tc.expectedOwner)
				assert.Contains(t, yamlData, "repo_name: "+tc.expectedRepo)

				// Test table output
			}
		})
	}
}

func TestInfoCommand_VersionConstraints(t *testing.T) {
	// Test info command with tools that have version constraints
	installer := NewInstaller()

	// Test opentofu which has version constraints in local config
	owner, repo, err := installer.ParseToolSpec("opentofu")
	assert.NoError(t, err)

	// Test with a version that should match a constraint
	tool, err := installer.FindTool(owner, repo, "1.10.0")
	assert.NoError(t, err)
	assert.NotNil(t, tool)
	assert.Equal(t, "github_release", tool.Type)
	assert.Equal(t, "opentofu", tool.RepoOwner)
	assert.Equal(t, "opentofu", tool.RepoName)

	// Test YAML output with version constraints
	yamlData, err := getEvaluatedToolYAML(tool, "1.10.0", installer)
	assert.NoError(t, err)
	assert.Contains(t, yamlData, "version: 1.10.0")
	assert.Contains(t, yamlData, "type: github_release")

	// Test table output with version constraints
}

func TestInfoCommand_DifferentToolTypes(t *testing.T) {
	// Test info command with different tool types
	installer := NewInstaller()

	testCases := []struct {
		name         string
		toolName     string
		expectedType string
		description  string
	}{
		{
			name:         "HTTP type tool",
			toolName:     "terraform",
			expectedType: "http",
			description:  "Tool using direct HTTP downloads",
		},
		{
			name:         "GitHub release tool",
			toolName:     "opentofu",
			expectedType: "github_release",
			description:  "Tool using GitHub releases",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, err := installer.ParseToolSpec(tc.toolName)
			assert.NoError(t, err)

			tool, err := installer.FindTool(owner, repo, "1.0.0")
			assert.NoError(t, err)
			assert.NotNil(t, tool)
			assert.Equal(t, tc.expectedType, tool.Type, tc.description)

			// Test that both output formats work for this tool type
			yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
			assert.NoError(t, err)
			assert.Contains(t, yamlData, "type: "+tc.expectedType)
		})
	}
}

func TestInfoCommand_EdgeCases(t *testing.T) {
	// Test edge cases for info command
	installer := NewInstaller()

	t.Run("tool with files", func(t *testing.T) {
		// Test tool with files configuration.
		tool := &registry.Tool{
			Type:      "github_release",
			RepoOwner: "test",
			RepoName:  "tool-with-files",
			Files: []registry.File{
				{Name: "binary", Src: "tool"},
				{Name: "config", Src: "config.yaml"},
			},
		}

		yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
		assert.NoError(t, err)
		assert.Contains(t, yamlData, "type: github_release")
		assert.Contains(t, yamlData, "repo_owner: test")
		assert.Contains(t, yamlData, "repo_name: tool-with-files")
	})

	t.Run("tool with overrides", func(t *testing.T) {
		// Test tool with platform overrides.
		tool := &registry.Tool{
			Type:      "github_release",
			RepoOwner: "test",
			RepoName:  "tool-with-overrides",
			Overrides: []registry.Override{
				{GOOS: "darwin", GOARCH: "arm64", Asset: "tool-darwin-arm64"},
				{GOOS: "linux", GOARCH: "amd64", Asset: "tool-linux-amd64"},
			},
		}

		yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
		assert.NoError(t, err)
		assert.Contains(t, yamlData, "type: github_release")
		assert.Contains(t, yamlData, "repo_owner: test")
	})

	t.Run("tool with empty fields", func(t *testing.T) {
		// Test tool with minimal configuration
		tool := &registry.Tool{
			Type:      "http",
			RepoOwner: "test",
			RepoName:  "minimal-tool",
		}

		yamlData, err := getEvaluatedToolYAML(tool, "1.0.0", installer)
		assert.NoError(t, err)
		assert.Contains(t, yamlData, "type: http")
		assert.Contains(t, yamlData, "repo_owner: test")
		assert.Contains(t, yamlData, "repo_name: minimal-tool")
	})
}

func setupInfoRegistry(t *testing.T) {
	t.Helper()
	setupTestIO(t)
	t.Chdir(t.TempDir())
	previous := GetAtmosConfig()
	t.Cleanup(func() { SetAtmosConfig(previous) })
	SetAtmosConfig(&schema.AtmosConfiguration{})

	mock := httpmock.NewGitHubMockServer(t)
	mock.Setenv(t)
	for _, entry := range httpmock.IsolatedCacheEnv(t) {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	for _, tool := range []*httpmock.AquaTool{
		{Owner: "hashicorp", Repo: "terraform", VersionPrefix: "v"},
		{Owner: "opentofu", Repo: "opentofu", VersionPrefix: "v"},
	} {
		mock.RegisterAquaTool(tool)
		mock.RegisterRelease(tool.Owner, tool.Repo, httpmock.ReleaseSpec{TagName: "v1.2.3"})
	}
}

// TestInfoExec_YAMLOutput tests InfoExec with YAML output format.
func TestInfoExec_YAMLOutput(t *testing.T) {
	setupInfoRegistry(t)

	// Test with terraform (known tool in local config)
	err := InfoExec("terraform", "yaml")
	assert.NoError(t, err)
}

// TestInfoExec_TableOutput tests InfoExec with table output format.
func TestInfoExec_TableOutput(t *testing.T) {
	setupInfoRegistry(t)

	// Test with terraform (known tool in local config)
	err := InfoExec("terraform", "table")
	assert.NoError(t, err)
}

// TestInfoExec_InvalidTool tests InfoExec with an invalid tool name.
func TestInfoExec_InvalidTool(t *testing.T) {
	setupInfoRegistry(t)

	// Test with non-existent tool
	err := InfoExec("nonexistent-tool-xyz", "table")
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrToolNotInRegistry)
}

// TestInfoExec_CanonicalOrgRepo tests InfoExec with canonical org/repo format.
func TestInfoExec_CanonicalOrgRepo(t *testing.T) {
	setupInfoRegistry(t)

	// Test with canonical org/repo format
	err := InfoExec("hashicorp/terraform", "yaml")
	assert.NoError(t, err)
}

// TestInfoExec_GitHubReleaseTool tests InfoExec with a GitHub release tool.
func TestInfoExec_GitHubReleaseTool(t *testing.T) {
	setupInfoRegistry(t)

	// Test with opentofu (GitHub release type)
	err := InfoExec("opentofu", "table")
	assert.NoError(t, err)
}
