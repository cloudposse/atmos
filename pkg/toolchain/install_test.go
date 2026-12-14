package toolchain

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/progress"
	bspinner "github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/tests/testhelpers/httpmock"
)

// newTestSpinner creates a spinner model for testing.
func newTestSpinner() *bspinner.Model {
	m := bspinner.New()
	return &m
}

// newTestProgressBar creates a progress bar model for testing.
func newTestProgressBar() *progress.Model {
	m := progress.New()
	return &m
}

func TestRightAlignInstallProgress(t *testing.T) {
	left := "⣾ Installing owner/tool@v1.0.0"
	tests := []struct {
		name       string
		downloaded int64
		total      int64
		width      int
		assertLine func(t *testing.T, line string)
	}{
		{
			name:       "shows downloaded and total bytes at the terminal edge",
			downloaded: 85 * 1024 * 1024,
			total:      100 * 1024 * 1024,
			width:      80,
			assertLine: func(t *testing.T, line string) {
				assert.True(t, strings.HasSuffix(line, "85.0 MB/100.0 MB"))
				assert.Equal(t, 80, lipgloss.Width(line))
			},
		},
		{
			name:       "does not wrap a narrow terminal",
			downloaded: 85 * 1024 * 1024,
			total:      100 * 1024 * 1024,
			width:      len(left),
			assertLine: func(t *testing.T, line string) {
				assert.Equal(t, left, line)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.assertLine(t, rightAlignInstallProgress(left, tt.downloaded, tt.total, tt.width))
		})
	}
}

func TestBatchRendererMarksCompletedDownloadAsVerifying(t *testing.T) {
	tool := toolInfo{owner: "owner", repo: "tool", version: "v1.0.0"}
	renderer := &batchRenderer{active: []activeInstall{{toolInfo: tool, phase: "Downloading"}}}

	renderer.updateProgress(tool, downloadProgress{downloaded: 100, total: 100})

	assert.Equal(t, "Verifying", renderer.active[0].phase)
}

func TestCollectBatchInstallEventsFailsForMissingTerminalResults(t *testing.T) {
	setupTestIO(t)
	events := make(chan batchEvent, 1)
	events <- batchEvent{
		tool:   toolInfo{owner: "owner", repo: "installed", version: "v1.0.0"},
		result: resultInstalled,
	}
	close(events)

	counts := collectBatchInstallEvents(events, &batchDisplay{renderer: &batchRenderer{total: 2}}, 2)
	err := counts.finish(2, false)

	assert.Equal(t, 1, counts.installed)
	assert.Equal(t, 1, counts.failed)
	assert.Equal(t, 2, counts.completed)
	assert.ErrorIs(t, err, errUtils.ErrToolInstall)
	assert.Contains(t, err.Error(), "1 tool installation(s) failed")
}

func TestInstallResolvesAliasFromToolVersions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Chdir(dir)

	// Write a .tool-versions file with the full alias key
	toolVersionsPath := filepath.Join(dir, DefaultToolVersionsFilePath)
	err := os.WriteFile(toolVersionsPath, []byte("opentofu/opentofu 1.10.0\n"), defaultFileWritePermissions)
	require.NoError(t, err)

	// Write a minimal tools.yaml with the alias
	toolsYamlPath := filepath.Join(dir, "tools.yaml")

	toolsYaml := `aliases:
  opentofu: opentofu/opentofu
`
	err = os.WriteFile(toolsYamlPath, []byte(toolsYaml), defaultFileWritePermissions)
	require.NoError(t, err)

	// Simulate install: should resolve alias 'opentofu' to 'opentofu/opentofu'
	mockResolver := &mockToolResolver{
		mapping: map[string][2]string{
			"terraform": {"hashicorp", "terraform"},
			"opentofu":  {"opentofu", "opentofu"},
			"kubectl":   {"kubernetes", "kubectl"},
			"helm":      {"helm", "helm"},
			"helmfile":  {"helmfile", "helmfile"},
		},
	}
	prevConfig := atmosConfig
	SetAtmosConfig(&schema.AtmosConfiguration{
		Toolchain: schema.Toolchain{
			FilePath: toolVersionsPath,
		},
	})
	t.Cleanup(func() { SetAtmosConfig(prevConfig) })
	binDir := filepath.Join(dir, ".atmos", "tools", "bin")
	installer := NewInstallerWithResolver(mockResolver, binDir)
	owner, repo, err := installer.ParseToolSpec("opentofu")
	assert.NoError(t, err)
	assert.Equal(t, "opentofu", owner)
	assert.Equal(t, "opentofu", repo)

	// Now test the install logic (mock actual install)
	// This should not error, as the alias is resolved and found in .tool-versions
	// We'll just call the lookup logic directly
	toolVersions, err := LoadToolVersions(toolVersionsPath)
	assert.NoError(t, err)
	version, exists := toolVersions.Tools[owner+"/"+repo]
	assert.True(t, exists)
	assert.Equal(t, []string{"1.10.0"}, version)
}

func TestRunInstallWithNoArgs(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file with some tools
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{
			"terraform": {"1.11.4"},
			"helm":      {"3.17.4"},
		},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Temporarily set the global toolVersionsFile variable.
	// InstallPath MUST be isolated to a per-test temp dir: RunInstall performs a
	// real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache
	// directory -- the exact directory CI's "atmos toolchain install --default"
	// step populates and the whole acceptance suite depends on for the rest of
	// the run. A test writing real downloaded binaries there races with every
	// other concurrently-running package's test process reading from it.
	prev := atmosConfig
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{
		VersionsFile: toolVersionsPath,
		InstallPath:  filepath.Join(tempDir, ".atmos", "tools"),
	}})
	t.Cleanup(func() { SetAtmosConfig(prev) })

	// Test that runInstall with no arguments doesn't error
	// This prevents regression where the function might error when no specific tool is provided
	err = RunInstall("", false, false, true, false)
	assert.NoError(t, err)
}

// TestRunInstall_WithValidToolSpec tests RunInstall with a valid tool@version specification.
func TestRunInstall_WithValidToolSpec(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Test installing a specific tool with version
	err = RunInstall("terraform@1.11.4", false, false, true, false)
	assert.NoError(t, err)

	// Verify the tool was added to .tool-versions. Read back from toolVersionsPath (the
	// path actually configured above via VersionsFile) -- NOT the bare
	// DefaultToolVersionsFilePath constant, which is CWD-relative (the package source
	// directory under `go test`, not this test's isolated tempDir) and can otherwise
	// silently pick up unrelated content left behind by whatever last wrote there.
	updatedToolVersions, err := LoadToolVersions(toolVersionsPath)
	require.NoError(t, err)
	assert.Contains(t, updatedToolVersions.Tools, "terraform")
	assert.Contains(t, updatedToolVersions.Tools["terraform"], "1.11.4")
}

// TestRunInstall_WithSetAsDefault tests RunInstall with setAsDefault flag.
func TestRunInstall_WithSetAsDefault(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file with existing versions
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{
			"terraform": {"1.11.3", "1.11.2"},
		},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Test installing with setAsDefault=true
	err = RunInstall("terraform@1.11.4", true, false, true, false)
	assert.NoError(t, err)

	// Verify the new version is first (default) in .tool-versions. Read back from
	// toolVersionsPath (see TestRunInstall_WithValidToolSpec for why not
	// DefaultToolVersionsFilePath).
	updatedToolVersions, err := LoadToolVersions(toolVersionsPath)
	require.NoError(t, err)
	assert.Contains(t, updatedToolVersions.Tools, "terraform")
	assert.Equal(t, "1.11.4", updatedToolVersions.Tools["terraform"][0])
}

// TestRunInstall_WithInvalidToolSpec tests RunInstall with an invalid tool specification.
func TestRunInstall_WithInvalidToolSpec(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Test with invalid tool spec (no version)
	err = RunInstall("nonexistent-tool", false, false, true, false)
	assert.Error(t, err)
}

// TestRunInstall_WithCanonicalFormat tests RunInstall with owner/repo@version format.
func TestRunInstall_WithCanonicalFormat(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Test installing with canonical owner/repo@version format
	err = RunInstall("hashicorp/terraform@1.11.4", false, false, true, false)
	assert.NoError(t, err)

	// Verify the tool was added to .tool-versions. Read back from toolVersionsPath (see
	// TestRunInstall_WithValidToolSpec for why not DefaultToolVersionsFilePath).
	// Note: The tool may be registered as "terraform" or "hashicorp/terraform" depending on alias resolution.
	updatedToolVersions, err := LoadToolVersions(toolVersionsPath)
	require.NoError(t, err)
	// Check for either key - the implementation may normalize to the shorter form
	terraformKey := ""
	if _, exists := updatedToolVersions.Tools["terraform"]; exists {
		terraformKey = "terraform"
	} else if _, exists := updatedToolVersions.Tools["hashicorp/terraform"]; exists {
		terraformKey = "hashicorp/terraform"
	}
	assert.NotEmpty(t, terraformKey, "Tool should be registered as either 'terraform' or 'hashicorp/terraform'")
	assert.Contains(t, updatedToolVersions.Tools[terraformKey], "1.11.4")
}

// latestInstallServer serves registry metadata, releases, and an executable without public HTTP calls.
func latestInstallServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry.yaml":
			_, _ = w.Write([]byte("packages:\n  - name: hashicorp/terraform\n"))
		case "/pkgs/hashicorp/terraform/registry.yaml":
			_, _ = w.Write([]byte("packages:\n  - name: hashicorp/terraform\n    version_prefix: v\n"))
		case "/repos/hashicorp/terraform/releases":
			_, _ = w.Write([]byte(`[{"tag_name":"v2.0.0","draft":true},{"tag_name":"v1.12.0-rc1","prerelease":true},{"tag_name":"v1.11.4"}]`))
		case "/terraform/1.11.4":
			_, _ = w.Write([]byte("test executable"))
		default:
			t.Errorf("unexpected toolchain request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// TestRunInstall_WithLatestKeyword tests RunInstall with the "latest" version keyword.
func TestRunInstall_WithLatestKeyword(t *testing.T) {
	for _, binaryName := range []string{"terraform", "terraform.exe"} {
		t.Run(binaryName, func(t *testing.T) {
			testRunInstallWithLatestKeyword(t, binaryName)
		})
	}
}

func mockLatestTerraformRelease(t *testing.T, binaryName string) string {
	t.Helper()
	mock := httpmock.NewGitHubMockServer(t)
	mock.Setenv(t)
	for _, entry := range httpmock.IsolatedCacheEnv(t) {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	mock.RegisterAquaTool(&httpmock.AquaTool{
		Owner: "hashicorp", Repo: "terraform", VersionPrefix: "v",
		Asset: binaryName, Format: "raw", BinaryName: binaryName,
	})
	// Latest resolution must ignore newer drafts and prereleases.
	mock.RegisterRelease("hashicorp", "terraform", httpmock.ReleaseSpec{TagName: "v2.0.0", Draft: true})
	mock.RegisterRelease("hashicorp", "terraform", httpmock.ReleaseSpec{TagName: "v1.12.0-rc1", Prerelease: true})
	mock.RegisterRelease("hashicorp", "terraform", httpmock.ReleaseSpec{TagName: "v1.11.4"})
	// Raw release downloads append .exe on Windows, so serve that exact asset name.
	assetName := installer.EnsureWindowsExeExtension(binaryName)
	mock.RegisterReleaseAsset("hashicorp", "terraform", "v1.11.4", assetName, []byte("test terraform binary"))
	return assetName
}

func testRunInstallWithLatestKeyword(t *testing.T, binaryName string) {
	t.Helper()
	setupTestIO(t)
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Chdir(tempDir)

	assetName := mockLatestTerraformRelease(t, binaryName)

	// Create a .tool-versions file
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Resolve latest through the local registry/API and install its release asset.
	require.NoError(t, RunInstall("terraform@latest", false, false, true, false))

	updatedToolVersions, err := LoadToolVersions(toolVersionsPath)
	require.NoError(t, err)
	assert.Equal(t, []string{"latest"}, updatedToolVersions.Tools["terraform"])
	// GetBinaryPath uses an explicit filename verbatim, including its platform suffix.
	binaryPath := NewInstaller().GetBinaryPath("hashicorp", "terraform", "1.11.4", assetName)
	content, err := os.ReadFile(binaryPath)
	require.NoError(t, err)
	assert.Equal(t, "test terraform binary", string(content))
}

func TestBatchInstallRepairsEmptyLatestPointer(t *testing.T) {
	setupTestIO(t)
	root := t.TempDir()
	t.Chdir(root)
	assetName := mockLatestTerraformRelease(t, "terraform")
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{InstallPath: root}}
	inst := NewInstallerForConfig(cfg)
	pointer := filepath.Join(inst.GetToolDir("hashicorp", "terraform"), "latest")
	require.NoError(t, os.MkdirAll(filepath.Dir(pointer), 0o700))
	require.NoError(t, os.WriteFile(pointer, []byte(" \n"), 0o600))

	const name = "hashicorp/terraform"
	require.NoError(t, RunAutomaticInstallBatchForConfig(cfg, []string{name + "@latest"}, false))
	latest, err := inst.ReadLatestFile("hashicorp", "terraform")
	require.NoError(t, err)
	require.Equal(t, "1.11.4", latest)
	binary, err := os.ReadFile(inst.GetBinaryPath("hashicorp", "terraform", latest, assetName))
	require.NoError(t, err)
	require.Equal(t, "test terraform binary", string(binary))

	tool := toolInfo{name: name, version: "latest"}
	state, err := installOrSkipTool(inst, tool, false, false)
	require.NoError(t, err)
	require.Equal(t, resultSkipped, state)

	// A real read failure still stops the batch before it tries to install.
	require.NoError(t, os.Remove(pointer))
	require.NoError(t, os.Mkdir(pointer, 0o700))
	state, err = installOrSkipTool(inst, tool, false, false)
	require.Equal(t, resultFailed, state)
	require.ErrorIs(t, err, installer.ErrFileOperation)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, pointer, pathErr.Path)
}

// TestRunInstall_Reinstall tests RunInstall with reinstallFlag=true.
func TestRunInstall_Reinstall(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create a .tool-versions file with existing tools
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	toolVersions := &ToolVersions{
		Tools: map[string][]string{
			"terraform": {"1.11.4"},
		},
	}
	err := SaveToolVersions(toolVersionsPath, toolVersions)
	require.NoError(t, err)

	// Set Atmos config. InstallPath MUST be isolated to a per-test temp dir: RunInstall
	// performs a real install via NewInstaller(), and without an explicit InstallPath,
	// GetInstallPath() falls back to the real, shared, XDG toolchain cache directory --
	// the exact directory CI's "atmos toolchain install --default" step populates and
	// the whole acceptance suite depends on for the rest of the run. A test writing real
	// downloaded binaries there races with every other concurrently-running package's
	// test process reading from it.
	prevConfig := atmosConfig
	installPath := filepath.Join(tempDir, ".atmos", "tools")
	SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: toolVersionsPath, InstallPath: installPath}})
	defer func() {
		SetAtmosConfig(prevConfig)
	}()

	// Test reinstalling all tools from .tool-versions
	err = RunInstall("", false, true, true, false)
	assert.NoError(t, err)
}

// TestPrintSummary tests the printSummary function with various scenarios.
func TestPrintSummary(t *testing.T) {
	tests := []struct {
		name      string
		installed int
		failed    int
		skipped   int
		total     int
		showHint  bool
	}{
		{
			name:      "all installed no skipped",
			installed: 3,
			failed:    0,
			skipped:   0,
			total:     3,
			showHint:  true,
		},
		{
			name:      "some installed some skipped",
			installed: 2,
			failed:    0,
			skipped:   1,
			total:     3,
			showHint:  false,
		},
		{
			name:      "some failed no skipped",
			installed: 1,
			failed:    2,
			skipped:   0,
			total:     3,
			showHint:  false,
		},
		{
			name:      "some failed some skipped",
			installed: 1,
			failed:    1,
			skipped:   1,
			total:     3,
			showHint:  true,
		},
		{
			name:      "no tools to install",
			installed: 0,
			failed:    0,
			skipped:   0,
			total:     0,
			showHint:  false,
		},
		{
			name:      "all skipped",
			installed: 0,
			failed:    0,
			skipped:   3,
			total:     3,
			showHint:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// printSummary writes to ui package which handles output formatting.
			// This test verifies the function doesn't panic with various input combinations.
			assert.NotPanics(t, func() {
				printSummary(tt.installed, tt.failed, tt.skipped, tt.total, tt.showHint)
			})
		})
	}
}

// TestPrintFailureSummary tests the printFailureSummary function.
func TestPrintFailureSummary(t *testing.T) {
	tests := []struct {
		name      string
		installed int
		failed    int
		skipped   int
	}{
		{
			name:      "failed with no skipped",
			installed: 1,
			failed:    2,
			skipped:   0,
		},
		{
			name:      "failed with some skipped",
			installed: 1,
			failed:    1,
			skipped:   1,
		},
		{
			name:      "all failed no skipped",
			installed: 0,
			failed:    3,
			skipped:   0,
		},
		{
			name:      "all failed some skipped",
			installed: 0,
			failed:    2,
			skipped:   1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// printFailureSummary writes to ui package which handles output formatting.
			// This test verifies the function doesn't panic with various input combinations.
			assert.NotPanics(t, func() {
				printFailureSummary(tt.installed, tt.failed, tt.skipped)
			})
		})
	}
}

// TestPrintSuccessSummary tests the printSuccessSummary function.
func TestPrintSuccessSummary(t *testing.T) {
	tests := []struct {
		name      string
		installed int
		skipped   int
		showHint  bool
	}{
		{
			name:      "installed with hint",
			installed: 3,
			skipped:   0,
			showHint:  true,
		},
		{
			name:      "installed without hint",
			installed: 3,
			skipped:   0,
			showHint:  false,
		},
		{
			name:      "installed and skipped with hint",
			installed: 2,
			skipped:   1,
			showHint:  true,
		},
		{
			name:      "installed and skipped without hint",
			installed: 2,
			skipped:   1,
			showHint:  false,
		},
		{
			name:      "all skipped with hint",
			installed: 0,
			skipped:   3,
			showHint:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// printSuccessSummary writes to ui package which handles output formatting.
			// This test verifies the function doesn't panic with various input combinations.
			assert.NotPanics(t, func() {
				printSuccessSummary(tt.installed, tt.skipped, tt.showHint)
			})
		})
	}
}

// TestBuildToolList tests the buildToolList function.
func TestBuildToolList(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create mock resolver - invalid tools are not in the mapping and return error.
	mockResolver := &mockToolResolver{
		mapping: map[string][2]string{
			"terraform":           {"hashicorp", "terraform"},
			"hashicorp/terraform": {"hashicorp", "terraform"},
			"opentofu":            {"opentofu", "opentofu"},
			"opentofu/opentofu":   {"opentofu", "opentofu"},
			// "invalid-tool-no-owner" is intentionally NOT in the mapping.
		},
	}

	binDir := filepath.Join(tempDir, ".atmos", "tools", "bin")
	installer := NewInstallerWithResolver(mockResolver, binDir)

	tests := []struct {
		name         string
		toolVersions *ToolVersions
		wantCount    int
	}{
		{
			name: "single tool single version",
			toolVersions: &ToolVersions{
				Tools: map[string][]string{
					"terraform": {"1.11.4"},
				},
			},
			wantCount: 1,
		},
		{
			name: "single tool multiple versions",
			toolVersions: &ToolVersions{
				Tools: map[string][]string{
					"terraform": {"1.11.4", "1.11.3"},
				},
			},
			wantCount: 2,
		},
		{
			name: "multiple tools",
			toolVersions: &ToolVersions{
				Tools: map[string][]string{
					"terraform": {"1.11.4"},
					"opentofu":  {"1.10.0"},
				},
			},
			wantCount: 2,
		},
		{
			name: "empty tool versions",
			toolVersions: &ToolVersions{
				Tools: map[string][]string{},
			},
			wantCount: 0,
		},
		{
			name: "invalid tool is skipped",
			toolVersions: &ToolVersions{
				Tools: map[string][]string{
					"invalid-tool-no-owner": {"1.0.0"},
					"terraform":             {"1.11.4"},
				},
			},
			wantCount: 1, // Only terraform should be included.
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toolList := buildToolList(installer, tt.toolVersions)
			assert.Len(t, toolList, tt.wantCount)
		})
	}
}

// TestShowProgress tests the showProgress function.
func TestShowProgress(t *testing.T) {
	// Create mock spinner and progress bar.
	spinner := newTestSpinner()
	progressBar := newTestProgressBar()

	tests := []struct {
		name   string
		tool   toolInfo
		state  progressState
		result string
	}{
		{
			name:   "installed result",
			tool:   toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			state:  progressState{index: 0, total: 3, result: resultInstalled, err: nil},
			result: resultInstalled,
		},
		{
			name:   "skipped result",
			tool:   toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			state:  progressState{index: 1, total: 3, result: resultSkipped, err: nil},
			result: resultSkipped,
		},
		{
			name:   "failed result",
			tool:   toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			state:  progressState{index: 2, total: 3, result: resultFailed, err: assert.AnError},
			result: resultFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// showProgress writes to ui package which handles output formatting.
			// This test verifies the function doesn't panic with various input combinations.
			assert.NotPanics(t, func() {
				showProgress(spinner, progressBar, tt.tool, tt.state)
			})
		})
	}
}

// TestRunInstallBatch tests the RunInstallBatch function.
func TestRunInstallBatch(t *testing.T) {
	for _, specs := range [][]string{nil, {}} {
		require.NoError(t, RunInstallBatch(specs, false))
	}
	t.Run("single tool delegates to RunInstall", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("ATMOS_XDG_CACHE_HOME", root)
		t.Setenv("ATMOS_XDG_DATA_HOME", root)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("local executable")) }))
		t.Cleanup(server.Close)
		prev := GetAtmosConfig()
		cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{
			InstallPath: filepath.Join(root, "tools"), VersionsFile: filepath.Join(root, ".tool-versions"), LockFile: filepath.Join(root, "toolchain.lock.yaml"),
			Registries: []schema.ToolchainRegistry{{Name: "local", Type: "atmos", Tools: map[string]any{"fixture/tool": map[string]any{"type": "http", "url": server.URL + "/tool", "format": "raw"}}}},
		}}
		SetAtmosConfig(cfg)
		t.Cleanup(func() { SetAtmosConfig(prev) })
		require.NoError(t, RunInstallBatch([]string{"fixture/tool@1.11.4"}, false))
		artifact := NewInstallerForConfig(cfg).GetBinaryPath("fixture", "tool", "1.11.4", "")
		data, err := os.ReadFile(artifact)
		require.NoError(t, err)
		require.Equal(t, "local executable", string(data))
	})
}

// TestInstallMultipleTools_InvalidSpecs tests installMultipleTools with invalid tool specs.
func TestInstallMultipleTools_InvalidSpecs(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Test with all invalid specs - should return nil (no valid tools to install).
	err := installMultipleTools([]string{"invalid-spec-no-version", "another-bad-spec"}, false)
	assert.NoError(t, err)
}

func TestRunInstallBatchWithOptionsRejectsInvalidConcurrency(t *testing.T) {
	err := RunInstallBatchWithOptions([]string{"terraform@1.0.0", "helm@3.0.0"}, BatchInstallOptions{MaxConcurrency: -1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max concurrency")
}

// TestSpinnerModel tests the spinnerModel Bubble Tea model.
func TestSpinnerModel(t *testing.T) {
	t.Run("initialSpinnerModel", func(t *testing.T) {
		model := initialSpinnerModel("Test message")
		assert.NotNil(t, model)
		assert.Equal(t, "Test message", model.message)
		assert.False(t, model.done)
	})

	t.Run("Init returns tick command", func(t *testing.T) {
		model := initialSpinnerModel("Test")
		cmd := model.Init()
		assert.NotNil(t, cmd)
	})

	t.Run("View returns message when not done", func(t *testing.T) {
		model := initialSpinnerModel("Test message")
		view := model.View()
		assert.Contains(t, view, "Test message")
	})

	t.Run("View returns empty when done", func(t *testing.T) {
		model := initialSpinnerModel("Test message")
		model.done = true
		view := model.View()
		assert.Empty(t, view)
	})

	t.Run("Update handles installDoneMsg", func(t *testing.T) {
		model := initialSpinnerModel("Test")
		updated, cmd := model.Update(installDoneMsg{})
		updatedModel := updated.(*spinnerModel)
		assert.True(t, updatedModel.done)
		assert.NotNil(t, cmd)
	})

	t.Run("Update handles bspinner.TickMsg", func(t *testing.T) {
		model := initialSpinnerModel("Test")
		_, cmd := model.Update(bspinner.TickMsg{})
		assert.NotNil(t, cmd)
	})

	t.Run("Update returns nil cmd for unknown msg", func(t *testing.T) {
		model := initialSpinnerModel("Test")
		_, cmd := model.Update("unknown message type")
		assert.Nil(t, cmd)
	})
}

// TestRunBubbleTeaSpinner tests the runBubbleTeaSpinner function.
func TestRunBubbleTeaSpinner(t *testing.T) {
	program := runBubbleTeaSpinner("Test message")
	assert.NotNil(t, program)
}

// TestInstallOrSkipTool tests the installOrSkipTool function.
func TestInstallOrSkipTool(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create mock resolver.
	mockResolver := &mockToolResolver{
		mapping: map[string][2]string{
			"terraform":           {"hashicorp", "terraform"},
			"hashicorp/terraform": {"hashicorp", "terraform"},
		},
	}

	binDir := filepath.Join(tempDir, ".atmos", "tools", "bin")
	installer := NewInstallerWithResolver(mockResolver, binDir)

	tests := []struct {
		name           string
		tool           toolInfo
		reinstallFlag  bool
		setupBinary    bool
		expectedResult string
	}{
		{
			name:           "tool not installed - installs",
			tool:           toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			reinstallFlag:  false,
			setupBinary:    false,
			expectedResult: resultInstalled,
		},
		{
			name:           "tool already installed - skips",
			tool:           toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			reinstallFlag:  false,
			setupBinary:    true,
			expectedResult: resultSkipped,
		},
		{
			name:           "tool already installed with reinstall flag - reinstalls",
			tool:           toolInfo{version: "1.11.4", owner: "hashicorp", repo: "terraform"},
			reinstallFlag:  true,
			setupBinary:    true,
			expectedResult: resultInstalled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setupBinary {
				// Create a mock binary.
				binaryPath := installer.GetBinaryPath(tt.tool.owner, tt.tool.repo, tt.tool.version, "")
				err := os.MkdirAll(filepath.Dir(binaryPath), 0o755)
				require.NoError(t, err)
				err = os.WriteFile(binaryPath, []byte("mock binary"), 0o755)
				require.NoError(t, err)
			}

			result, err := installOrSkipTool(installer, tt.tool, tt.reinstallFlag, false)

			// Skip case should never fail since no download is attempted.
			if tt.expectedResult == resultSkipped {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedResult, result)
			} else if err == nil {
				// Install cases may fail in CI without network - accept either success or network error.
				// Network errors are acceptable in CI - code path is exercised either way.
				assert.Equal(t, tt.expectedResult, result)
			}
		})
	}
}

// TestInstallFromToolVersions_EmptyFile tests installFromToolVersions with an empty file.
func TestInstallFromToolVersions_EmptyFile(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)

	// Create an empty .tool-versions file.
	toolVersionsPath := filepath.Join(tempDir, DefaultToolVersionsFilePath)
	err := os.WriteFile(toolVersionsPath, []byte(""), 0o644)
	require.NoError(t, err)

	// Should not error when file is empty.
	err = installFromToolVersions(toolVersionsPath, false, false)
	assert.NoError(t, err)
}

// TestInstallFromToolVersions_InvalidPath tests installFromToolVersions with invalid path.
func TestInstallFromToolVersions_InvalidPath(t *testing.T) {
	err := installFromToolVersions(filepath.Join(t.TempDir(), "does-not-exist", ".tool-versions"), false, false)
	assert.Error(t, err)
}

// TestRunInstall_PRVersionFormat tests that RunInstall detects PR version format.
func TestRunInstall_PRVersionFormat(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	// Ensure no GitHub token is available so InstallFromPR fails fast.
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	// "pr:9999" should be detected as a PR version.
	err := RunInstall("pr:9999", false, false, false, false)
	// It will fail because no GitHub token, but the PR detection path is exercised.
	assert.Error(t, err)
}

// TestRunInstall_SHAVersionFormat tests that RunInstall detects SHA version format.
func TestRunInstall_SHAVersionFormat(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	// Ensure no GitHub token is available so InstallFromSHA fails fast.
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	// "sha:ceb7526" should be detected as a SHA version.
	err := RunInstall("sha:ceb7526", false, false, false, false)
	// It will fail because no GitHub token, but the SHA detection path is exercised.
	assert.Error(t, err)
}

// TestRunInstall_PRVersionInToolSpec tests PR version after @ in tool spec.
func TestRunInstall_PRVersionInToolSpec(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	// "atmos@pr:9999" should parse the tool and then detect PR version.
	err := RunInstall("atmos@pr:9999", false, false, false, false)
	assert.Error(t, err)
}

// TestRunInstall_SHAVersionInToolSpec tests SHA version after @ in tool spec.
func TestRunInstall_SHAVersionInToolSpec(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("ATMOS_GITHUB_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	// "atmos@sha:ceb7526" should parse the tool and then detect SHA version.
	err := RunInstall("atmos@sha:ceb7526", false, false, false, false)
	assert.Error(t, err)
}

// TestInstallOptions tests the InstallOptions struct.
func TestInstallOptions(t *testing.T) {
	opts := InstallOptions{
		IsLatest:               true,
		ShowProgressBar:        true,
		ShowInstallDetails:     true,
		ShowHint:               true,
		SkipToolVersionsUpdate: true,
	}

	assert.True(t, opts.IsLatest)
	assert.True(t, opts.ShowProgressBar)
	assert.True(t, opts.ShowInstallDetails)
	assert.True(t, opts.ShowHint)
	assert.True(t, opts.SkipToolVersionsUpdate)
}

func TestExplicitDevelopmentPreflightIgnoresBrokenManifest(t *testing.T) {
	dir := t.TempDir()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: filepath.Join(dir, ".tool-versions")}}
	prev := GetAtmosConfig()
	SetAtmosConfig(cfg)
	t.Cleanup(func() { SetAtmosConfig(prev) })
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("no-version\n"), 0o600))
	for _, spec := range []string{"pr:2038", "sha:ceb7526"} {
		handled, err := RunPackageRequests(t.Context(), []string{spec}, PackageOptions{Action: "install"})
		require.NoError(t, err)
		require.False(t, handled)
		handled, err = RunPackageRequests(t.Context(), []string{spec}, PackageOptions{Action: "preview"})
		require.NoError(t, err)
		require.True(t, handled)
		cfg.Toolchain.FrozenLockFile = true
		_, err = RunPackageRequests(t.Context(), []string{spec}, PackageOptions{Action: "install"})
		require.ErrorIs(t, err, errUtils.ErrFrozenLockfile)
		cfg.Toolchain.FrozenLockFile = false
	}
	_, err := RunPackageRequests(t.Context(), []string{"jq"}, PackageOptions{Action: "install"})
	require.ErrorContains(t, err, "missing version")
}
