package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	ckerrors "github.com/cockroachdb/errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInitCliConfig_ExplicitBasePath_DotSlash_ResolvesRelativeToCWD verifies that when
// AtmosBasePath uses a dot-slash prefix (e.g., "./.terraform/modules/monorepo"), it resolves
// relative to CWD. This is Tyler's scenario: the dot-slash explicitly anchors to CWD.
func TestInitCliConfig_ExplicitBasePath_DotSlash_ResolvesRelativeToCWD(t *testing.T) {
	// Create a temp directory to simulate a project layout.
	tmpDir := t.TempDir()

	// Resolve symlinks (macOS /var -> /private/var).
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Create a subdirectory to simulate CWD being different from project root.
	subDir := filepath.Join(tmpDir, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(subDir, 0o755))

	// Create a relative base path target with dot-slash prefix.
	relBasePath := filepath.Join(".", ".terraform", "modules", "monorepo")
	absTarget := filepath.Join(subDir, ".terraform", "modules", "monorepo")
	require.NoError(t, os.MkdirAll(absTarget, 0o755))

	// Create minimal atmos.yaml in the target.
	atmosYaml := filepath.Join(absTarget, "atmos.yaml")
	require.NoError(t, os.WriteFile(atmosYaml, []byte("base_path: ./\nstacks:\n  base_path: stacks\n"), 0o644))

	// Create stacks directory so config loading doesn't fail.
	require.NoError(t, os.MkdirAll(filepath.Join(absTarget, "stacks"), 0o755))

	// Change to the subdirectory (simulating terraform-provider-utils context).
	t.Chdir(subDir)

	// Provide AtmosBasePath with dot-slash prefix — this is a runtime source.
	configAndStacksInfo := schema.ConfigAndStacksInfo{
		AtmosBasePath: relBasePath,
	}

	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	// The base path should resolve to CWD + relative path (dot-slash = CWD anchor).
	assert.True(t, filepath.IsAbs(atmosConfig.BasePathAbsolute),
		"BasePathAbsolute should be absolute, got: %s", atmosConfig.BasePathAbsolute)
	assert.Equal(t, absTarget, atmosConfig.BasePathAbsolute,
		"Dot-slash AtmosBasePath should resolve relative to CWD, not config dir")
}

// TestInitCliConfig_ExplicitBasePath_AbsolutePassedThrough verifies that an absolute
// AtmosBasePath is passed through without modification.
func TestInitCliConfig_ExplicitBasePath_AbsolutePassedThrough(t *testing.T) {
	tmpDir := t.TempDir()

	// Resolve symlinks (macOS /var -> /private/var).
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Create minimal atmos.yaml.
	require.NoError(t, os.WriteFile(
		filepath.Join(tmpDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "stacks"), 0o755))

	configAndStacksInfo := schema.ConfigAndStacksInfo{
		AtmosBasePath: tmpDir,
	}

	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	assert.Equal(t, tmpDir, atmosConfig.BasePath,
		"Absolute AtmosBasePath should be used as-is")
}

// TestInitCliConfig_EmptyBasePath_DefaultsToAbsolute verifies that when AtmosBasePath is empty,
// the default resolution produces an absolute path.
func TestInitCliConfig_EmptyBasePath_DefaultsToAbsolute(t *testing.T) {
	configAndStacksInfo := schema.ConfigAndStacksInfo{
		AtmosBasePath: "",
	}

	// InitCliConfig with processStacks=false — BasePath gets populated by AtmosConfigAbsolutePaths.
	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	// After AtmosConfigAbsolutePaths, BasePath should be absolute (from git root, config dir, or CWD).
	if atmosConfig.BasePath != "" {
		assert.True(t, filepath.IsAbs(atmosConfig.BasePath),
			"Default BasePath should be absolute, got: %s", atmosConfig.BasePath)
	}
}

// TestInitCliConfig_EnvVarBasePath_DotSlash_ResolvesRelativeToCWD verifies that when
// ATMOS_BASE_PATH is set with a dot-slash prefix, it resolves relative to CWD.
// This is Tyler's scenario: ATMOS_BASE_PATH=./.terraform/modules/monorepo on Spacelift.
func TestInitCliConfig_EnvVarBasePath_DotSlash_ResolvesRelativeToCWD(t *testing.T) {
	tmpDir := t.TempDir()

	// Resolve symlinks (macOS /var -> /private/var).
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Create a subdirectory to simulate CWD being a component directory.
	subDir := filepath.Join(tmpDir, "components", "terraform", "iam-delegated-roles")
	require.NoError(t, os.MkdirAll(subDir, 0o755))

	// Create the relative base path target with dot-slash prefix.
	relBasePath := filepath.Join(".", ".terraform", "modules", "monorepo")
	absTarget := filepath.Join(subDir, ".terraform", "modules", "monorepo")
	require.NoError(t, os.MkdirAll(absTarget, 0o755))

	// Create minimal atmos.yaml in the target.
	require.NoError(t, os.WriteFile(
		filepath.Join(absTarget, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(absTarget, "stacks"), 0o755))

	// Change to the component directory.
	t.Chdir(subDir)

	// Set ATMOS_BASE_PATH with dot-slash prefix (Tyler's fix).
	// Resolves to CWD (not config dir). In shell context, "." means "here" is CWD.
	t.Setenv("ATMOS_BASE_PATH", relBasePath)

	// No AtmosBasePath in struct — the env var is the source.
	configAndStacksInfo := schema.ConfigAndStacksInfo{}

	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	// After AtmosConfigAbsolutePaths, BasePathAbsolute should resolve to CWD + relBasePath.
	assert.True(t, filepath.IsAbs(atmosConfig.BasePathAbsolute),
		"BasePathAbsolute should be absolute, got: %s", atmosConfig.BasePathAbsolute)
	assert.Equal(t, absTarget, atmosConfig.BasePathAbsolute,
		"ATMOS_BASE_PATH env var with dot-slash should resolve relative to CWD")
}

// TestInitCliConfig_EnvVarBasePath_Dot_ResolvesToCWD verifies that ATMOS_BASE_PATH=.
// Resolves to CWD (not config dir). In shell context, "." means "here" is CWD.
func TestInitCliConfig_EnvVarBasePath_Dot_ResolvesToCWD(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Create project layout: config in one dir, CWD in another.
	configDir := filepath.Join(tmpDir, "config")
	cwdDir := filepath.Join(tmpDir, "workdir")
	require.NoError(t, os.MkdirAll(configDir, 0o755))
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))

	// Create atmos.yaml in configDir.
	require.NoError(t, os.WriteFile(
		filepath.Join(configDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(cwdDir, "stacks"), 0o755))

	t.Chdir(cwdDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", configDir)
	t.Setenv("ATMOS_BASE_PATH", ".")
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")

	atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	// ATMOS_BASE_PATH=. in shell context should resolve to CWD, not config dir.
	assert.Equal(t, cwdDir, atmosConfig.BasePathAbsolute,
		"ATMOS_BASE_PATH=. should resolve to CWD (shell convention), not config dir")
}

// TestResolveAbsolutePath_DotPrefix_SourceAware verifies that dot-prefixed paths
// resolve differently based on source: config → config dir, runtime → CWD.
func TestResolveAbsolutePath_DotPrefix_SourceAware(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	configDir := filepath.Join(tmpDir, "config")
	cwdDir := filepath.Join(tmpDir, "workdir")
	require.NoError(t, os.MkdirAll(configDir, 0o755))
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))

	t.Chdir(cwdDir)

	tests := []struct {
		name     string
		path     string
		source   string
		expected string
	}{
		{
			name:     "dot from config resolves to config dir",
			path:     ".",
			source:   "",
			expected: configDir,
		},
		{
			name:     "dot from runtime resolves to CWD",
			path:     ".",
			source:   "runtime",
			expected: cwdDir,
		},
		{
			name:     "dot-slash-foo from config resolves to config dir",
			path:     "./foo",
			source:   "",
			expected: filepath.Join(configDir, "foo"),
		},
		{
			name:     "dot-slash-foo from runtime resolves to CWD",
			path:     "./foo",
			source:   "runtime",
			expected: filepath.Join(cwdDir, "foo"),
		},
		{
			name:     "dot-dot from config resolves relative to config dir",
			path:     "..",
			source:   "",
			expected: tmpDir,
		},
		{
			name:     "dot-dot from runtime resolves relative to CWD",
			path:     "..",
			source:   "runtime",
			expected: tmpDir,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := resolveAbsolutePath(tt.path, configDir, tt.source)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestResolveAbsolutePath_BarePath_SourceIndependent verifies that bare paths
// (no dot prefix) go through the same git root search regardless of source.
func TestResolveAbsolutePath_BarePath_SourceIndependent(t *testing.T) {
	gitRoot := getGitRootOrEmpty()
	require.NotEmpty(t, gitRoot, "test requires git root discovery")

	// "go.mod" exists at git root — bare path should find it regardless of source.
	_, err := os.Stat(filepath.Join(gitRoot, "go.mod"))
	require.NoError(t, err)

	t.Chdir(filepath.Join(gitRoot, "pkg", "config"))

	configResult, err := resolveAbsolutePath("go.mod", "", "")
	require.NoError(t, err)

	runtimeResult, err := resolveAbsolutePath("go.mod", "", "runtime")
	require.NoError(t, err)

	// Both should resolve to git root — bare paths are source-independent.
	assert.Equal(t, filepath.Join(gitRoot, "go.mod"), configResult,
		"bare path from config should resolve via git root")
	assert.Equal(t, filepath.Join(gitRoot, "go.mod"), runtimeResult,
		"bare path from runtime should resolve via git root (same as config)")
	assert.Equal(t, configResult, runtimeResult,
		"bare paths must resolve identically regardless of source")
}

// TestTryResolveWithGitRoot_ExistingPathAtGitRoot verifies that when a simple relative path
// exists at the git root, resolveAbsolutePath returns the git-root-joined path.
func TestTryResolveWithGitRoot_ExistingPathAtGitRoot(t *testing.T) {
	gitRoot := getGitRootOrEmpty()
	require.NotEmpty(t, gitRoot, "test requires git root discovery")

	pathAtGitRoot := "go.mod"
	_, err := os.Stat(filepath.Join(gitRoot, pathAtGitRoot))
	require.NoError(t, err)

	t.Chdir(filepath.Join(gitRoot, "pkg", "config"))

	resolved, err := resolveAbsolutePath(pathAtGitRoot, "", "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(gitRoot, pathAtGitRoot), resolved)
}

// TestTryResolveWithGitRoot_CWDFallback verifies that when a simple relative path does NOT
// exist at the git root but DOES exist relative to CWD, the resolver falls back to the
// CWD-relative path.
func TestTryResolveWithGitRoot_CWDFallback(t *testing.T) {
	gitRoot := getGitRootOrEmpty()
	require.NotEmpty(t, gitRoot, "test requires git root discovery")

	cwdDir := filepath.Join(gitRoot, "pkg", "config", "testdata-cwd-fallback")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Cleanup(func() { os.RemoveAll(cwdDir) })

	cwdOnlyPath := "test-cwd-fallback-unique-dir-12345"
	absExpected := filepath.Join(cwdDir, cwdOnlyPath)
	require.NoError(t, os.MkdirAll(absExpected, 0o755))
	t.Cleanup(func() { os.RemoveAll(absExpected) })

	_, statErr := os.Stat(filepath.Join(gitRoot, cwdOnlyPath))
	require.True(t, os.IsNotExist(statErr), "path should not exist at git root")

	t.Chdir(cwdDir)

	resolved, err := resolveAbsolutePath(cwdOnlyPath, "", "")
	require.NoError(t, err)
	assert.Equal(t, absExpected, resolved,
		"should fall back to CWD-relative path when git root path doesn't exist")
}

// TestTryResolveWithGitRoot_NeitherExists verifies that when a simple relative path exists
// at neither git root nor CWD, the resolver returns the git-root-joined path.
func TestTryResolveWithGitRoot_NeitherExists(t *testing.T) {
	gitRoot := getGitRootOrEmpty()
	require.NotEmpty(t, gitRoot, "test requires git root discovery")

	nonexistentPath := "nonexistent-path-that-should-not-exist-anywhere-12345"

	resolved, err := resolveAbsolutePath(nonexistentPath, "", "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(gitRoot, nonexistentPath), resolved,
		"should return git-root-joined path when neither location exists")
}

// TestResolveDotPrefixPath_NoConfigPath_FallsToCWD verifies that when source is config
// but no cliConfigPath is provided, dot-prefixed paths fall back to CWD.
func TestResolveDotPrefixPath_NoConfigPath_FallsToCWD(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	cwdDir := filepath.Join(tmpDir, "workdir")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Chdir(cwdDir)

	// Config source with empty cliConfigPath — should fall back to CWD.
	result, err := resolveAbsolutePath(".", "", "")
	require.NoError(t, err)
	assert.Equal(t, cwdDir, result,
		"dot from config with no cliConfigPath should fall back to CWD")

	// Same for dot-slash-foo.
	result, err = resolveAbsolutePath("./sub", "", "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(cwdDir, "sub"), result,
		"dot-slash from config with no cliConfigPath should fall back to CWD")
}

// TestResolveDotPrefixPath_DotDotSlash_Runtime verifies "../foo" from runtime resolves to CWD.
func TestResolveDotPrefixPath_DotDotSlash_Runtime(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	cwdDir := filepath.Join(tmpDir, "a", "b")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Chdir(cwdDir)

	result, err := resolveAbsolutePath("../c", filepath.Join(tmpDir, "config"), "runtime")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(tmpDir, "a", "c"), result,
		"../c from runtime should resolve relative to CWD")
}

// TestResolveAbsolutePath_AbsolutePassThrough verifies absolute paths pass through unchanged.
func TestResolveAbsolutePath_AbsolutePassThrough(t *testing.T) {
	// Use a real absolute path from the OS to avoid Windows drive-letter issues.
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	absPath := filepath.Join(tmpDir, "some", "absolute", "path")
	configPath := filepath.Join(tmpDir, "config")

	result, err := resolveAbsolutePath(absPath, configPath, "")
	require.NoError(t, err)
	assert.Equal(t, absPath, result, "absolute path should pass through unchanged")

	result, err = resolveAbsolutePath(absPath, "", "runtime")
	require.NoError(t, err)
	assert.Equal(t, absPath, result, "absolute path should pass through regardless of source")
}

// TestTryResolveWithConfigPath_AllBranches covers tryResolveWithConfigPath branches.
func TestTryResolveWithConfigPath_AllBranches(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	configDir := filepath.Join(tmpDir, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	cwdDir := filepath.Join(tmpDir, "cwd")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Chdir(cwdDir)

	tests := []struct {
		name       string
		path       string
		configPath string
		expected   string
	}{
		{
			name:       "empty path with config path returns config path",
			path:       "",
			configPath: configDir,
			expected:   configDir,
		},
		{
			name:       "relative path with config path joins them",
			path:       "stacks",
			configPath: configDir,
			expected:   filepath.Join(configDir, "stacks"),
		},
		{
			name:       "empty path and empty config path returns CWD",
			path:       "",
			configPath: "",
			expected:   cwdDir,
		},
		{
			name:       "relative path with empty config path resolves to CWD",
			path:       "stacks",
			configPath: "",
			expected:   filepath.Join(cwdDir, "stacks"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tryResolveWithConfigPath("", tt.path, tt.configPath, "")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestResolveAbsolutePath_BarePathNoGitRoot verifies that bare paths without git root
// fall back to config dir, then CWD.
func TestResolveAbsolutePath_BarePathNoGitRoot(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	configDir := filepath.Join(tmpDir, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	t.Chdir(tmpDir)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")

	// Bare path with config dir and no git root → config dir join.
	result, err := resolveAbsolutePath("stacks", configDir, "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(configDir, "stacks"), result,
		"bare path without git root should resolve via config dir")

	// Bare path with no config dir and no git root → CWD join.
	result, err = resolveAbsolutePath("stacks", "", "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(tmpDir, "stacks"), result,
		"bare path without git root and config dir should resolve via CWD")
}

// =============================================================================
// Bug reproduction tests for: 2026-03-19-failed-to-find-import-no-git-root-fallback
//
// These tests reproduce the scenario where ATMOS_BASE_PATH is set to a bare
// relative path (e.g., ".terraform/modules/monorepo") on a CI worker WITHOUT
// a .git directory. The v1.210.1 fix added os.Stat + CWD fallback to
// tryResolveWithGitRoot, but when git root is unavailable, the code falls
// through to tryResolveWithConfigPath which lacks the same fallback.
// =============================================================================

// TestTryResolveWithConfigPath_CWDFallback_BarePathExistsAtCWD reproduces the
// core bug: when cliConfigPath is set but the config-dir-joined path doesn't
// exist, and the CWD-relative path DOES exist, tryResolveWithConfigPath should
// fall back to the CWD path. Currently it unconditionally returns the
// config-dir-joined path (which doesn't exist).
//
// This is the exact CI scenario:
//   - CWD = /workspace/components/terraform/iam-delegated-roles/
//   - cliConfigPath = /workspace (where atmos.yaml was found walking up)
//   - path = ".terraform/modules/monorepo"
//   - /workspace/.terraform/modules/monorepo → DOES NOT EXIST
//   - /workspace/components/terraform/iam-delegated-roles/.terraform/modules/monorepo → EXISTS
func TestTryResolveWithConfigPath_CWDFallback_BarePathExistsAtCWD(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Simulate CI layout:
	// /workspace/
	// ├── atmos.yaml (config dir = /workspace)
	// └── components/terraform/iam-delegated-roles/
	//     └── .terraform/modules/monorepo/  (target — exists only here)
	workspaceDir := filepath.Join(tmpDir, "workspace")
	componentDir := filepath.Join(workspaceDir, "components", "terraform", "iam-delegated-roles")
	targetAtCWD := filepath.Join(componentDir, ".terraform", "modules", "monorepo")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	require.NoError(t, os.MkdirAll(targetAtCWD, 0o755))

	// Verify the path does NOT exist at config dir (workspace root).
	targetAtConfigDir := filepath.Join(workspaceDir, ".terraform", "modules", "monorepo")
	_, statErr := os.Stat(targetAtConfigDir)
	require.True(t, os.IsNotExist(statErr), "path must NOT exist at config dir for this test")

	// CWD is the component directory.
	t.Chdir(componentDir)

	// tryResolveWithConfigPath should fall back to CWD when config-dir path doesn't exist.
	// Source is "runtime" because the path comes from ATMOS_BASE_PATH env var.
	resolved, err := tryResolveWithConfigPath("", ".terraform/modules/monorepo", workspaceDir, "runtime")
	require.NoError(t, err)

	// BUG: currently returns /workspace/.terraform/modules/monorepo (doesn't exist).
	// EXPECTED: /workspace/components/terraform/iam-delegated-roles/.terraform/modules/monorepo
	assert.Equal(t, targetAtCWD, resolved,
		"tryResolveWithConfigPath should fall back to CWD when config-dir path doesn't exist")
}

// TestTryResolveWithConfigPath_ConfigDirPathExists verifies that when the
// config-dir-joined path DOES exist, it is returned (unchanged behavior).
func TestTryResolveWithConfigPath_ConfigDirPathExists(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	configDir := filepath.Join(tmpDir, "config")
	targetDir := filepath.Join(configDir, "stacks")
	require.NoError(t, os.MkdirAll(targetDir, 0o755))

	cwdDir := filepath.Join(tmpDir, "cwd")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Chdir(cwdDir)

	resolved, err := tryResolveWithConfigPath("", "stacks", configDir, "")
	require.NoError(t, err)
	assert.Equal(t, targetDir, resolved,
		"should return config-dir-joined path when it exists")
}

// TestTryResolveWithConfigPath_NeitherExists verifies that when neither the
// config-dir-joined path nor the CWD-relative path exist, the config-dir-joined
// path is returned (for consistent error messages).
func TestTryResolveWithConfigPath_NeitherExists(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	configDir := filepath.Join(tmpDir, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	cwdDir := filepath.Join(tmpDir, "cwd")
	require.NoError(t, os.MkdirAll(cwdDir, 0o755))
	t.Chdir(cwdDir)

	resolved, err := tryResolveWithConfigPath("", "nonexistent-path-xyz", configDir, "")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(configDir, "nonexistent-path-xyz"), resolved,
		"should return config-dir-joined path when neither location exists")
}

// TestResolveAbsolutePath_BarePathNoGitRoot_CWDFallback is the end-to-end
// reproduction of the CI bug. It disables git root discovery and verifies that
// a bare path resolves to CWD when the config-dir path doesn't exist.
//
// This reproduces the exact user scenario:
//   - ATMOS_GIT_ROOT_BASEPATH=false (no .git on CI)
//   - ATMOS_BASE_PATH=.terraform/modules/monorepo (bare path, not dot-prefixed)
//   - CWD = component directory (where .terraform/modules/monorepo exists)
//   - atmos.yaml found at workspace root (cliConfigPath = workspace root)
//   - Expected: resolves to CWD/.terraform/modules/monorepo
//   - Actual (bug): resolves to workspace/.terraform/modules/monorepo (doesn't exist)
func TestResolveAbsolutePath_BarePathNoGitRoot_CWDFallback(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Layout:
	// /tmp/workspace/         (config dir — atmos.yaml location)
	// /tmp/workspace/components/terraform/vpc/  (CWD)
	// /tmp/workspace/components/terraform/vpc/.terraform/modules/monorepo/  (target)
	workspaceDir := filepath.Join(tmpDir, "workspace")
	componentDir := filepath.Join(workspaceDir, "components", "terraform", "vpc")
	targetDir := filepath.Join(componentDir, ".terraform", "modules", "monorepo")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	require.NoError(t, os.MkdirAll(targetDir, 0o755))

	// Target must NOT exist at workspace root.
	_, statErr := os.Stat(filepath.Join(workspaceDir, ".terraform", "modules", "monorepo"))
	require.True(t, os.IsNotExist(statErr))

	t.Chdir(componentDir)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")

	resolved, err := resolveAbsolutePath(".terraform/modules/monorepo", workspaceDir, "runtime")
	require.NoError(t, err)

	// BUG: returns workspace/.terraform/modules/monorepo (doesn't exist).
	// EXPECTED: CWD/.terraform/modules/monorepo (exists).
	assert.Equal(t, targetDir, resolved,
		"bare path with no git root should fall back to CWD when config-dir path doesn't exist")
}

// TestInitCliConfig_BareBasePath_NoGitRoot_CWDFallback is the full integration
// test reproducing the user's CI scenario end-to-end through InitCliConfig.
//
// Simulates:
//   - A Spacelift CI worker with no .git directory
//   - ATMOS_BASE_PATH=.terraform/modules/monorepo (env var, bare path)
//   - CWD is a component directory inside the workspace
//   - atmos.yaml exists at the workspace root AND inside the monorepo
//   - The monorepo is cloned inside CWD/.terraform/modules/monorepo/
func TestInitCliConfig_BareBasePath_NoGitRoot_CWDFallback(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	// Layout:
	// /workspace/
	// ├── atmos.yaml              (workspace-level config)
	// └── components/terraform/iam-delegated-roles/
	//     └── .terraform/modules/monorepo/
	//         ├── atmos.yaml      (monorepo config)
	//         ├── stacks/
	//         │   └── deploy.yaml
	//         └── components/terraform/
	workspaceDir := filepath.Join(tmpDir, "workspace")
	componentDir := filepath.Join(workspaceDir, "components", "terraform", "iam-delegated-roles")
	monorepoDir := filepath.Join(componentDir, ".terraform", "modules", "monorepo")

	// Create workspace-level atmos.yaml.
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(workspaceDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n  included_paths:\n    - \"**/*\"\n  excluded_paths: []\n  name_pattern: \"{stage}\"\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(workspaceDir, "stacks"), 0o755))

	// Create monorepo inside component dir.
	require.NoError(t, os.MkdirAll(componentDir, 0o755))
	require.NoError(t, os.MkdirAll(monorepoDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(monorepoDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n  included_paths:\n    - \"**/*\"\n  excluded_paths: []\n  name_pattern: \"{stage}\"\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(monorepoDir, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(monorepoDir, "components", "terraform"), 0o755))

	// Create a minimal stack file so processing doesn't fail.
	require.NoError(t, os.WriteFile(
		filepath.Join(monorepoDir, "stacks", "deploy.yaml"),
		[]byte("vars:\n  stage: dev\n"),
		0o644,
	))

	// Set up the CI environment.
	t.Chdir(componentDir)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false") // No .git on Spacelift
	t.Setenv("ATMOS_BASE_PATH", ".terraform/modules/monorepo")

	configAndStacksInfo := schema.ConfigAndStacksInfo{}

	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	// BUG: BasePathAbsolute resolves to workspace/.terraform/modules/monorepo (doesn't exist).
	// EXPECTED: componentDir/.terraform/modules/monorepo (exists).
	assert.Equal(t, monorepoDir, atmosConfig.BasePathAbsolute,
		"ATMOS_BASE_PATH bare relative path should resolve to CWD on CI without .git")

	// Stacks path should be inside the monorepo.
	expectedStacksPath := filepath.Join(monorepoDir, "stacks")
	assert.Equal(t, expectedStacksPath, atmosConfig.StacksBaseAbsolutePath,
		"stacks base path should be inside the resolved monorepo")
}

// TestInitCliConfig_BasePathSource_SetForStructField verifies that BasePathSource
// is set to "runtime" when AtmosBasePath is provided via struct field.
func TestInitCliConfig_BasePathSource_SetForStructField(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(
		filepath.Join(tmpDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "stacks"), 0o755))

	configAndStacksInfo := schema.ConfigAndStacksInfo{
		AtmosBasePath: tmpDir,
	}

	atmosConfig, err := InitCliConfig(configAndStacksInfo, false)
	require.NoError(t, err)

	assert.Equal(t, "runtime", atmosConfig.BasePathSource,
		"BasePathSource should be 'runtime' when AtmosBasePath is set via struct field")
}

// TestInitCliConfig_BasePathSource_SetForEnvVar verifies that BasePathSource
// is set to "runtime" when ATMOS_BASE_PATH env var is provided.
func TestInitCliConfig_BasePathSource_SetForEnvVar(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir, err := filepath.EvalSymlinks(tmpDir)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(
		filepath.Join(tmpDir, "atmos.yaml"),
		[]byte("base_path: ./\nstacks:\n  base_path: stacks\n"),
		0o644,
	))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "stacks"), 0o755))
	t.Chdir(tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	assert.Equal(t, "runtime", atmosConfig.BasePathSource,
		"BasePathSource should be 'runtime' when ATMOS_BASE_PATH env var is set")
}

// TestFindAllStackConfigsInPathsForStack_ErrorWrapping verifies that when every
// included_paths entry matches nothing (e.g. the whole stacks directory doesn't exist),
// the function still errors -- with ErrNoStackManifestsFound, not ErrFailedToFindImport.
//
// Prior to cloudposse/atmos#2867's fix, a single entry matching nothing surfaced
// ErrFailedToFindImport directly from inside the per-path loop, which also meant a SECOND,
// valid included_paths entry earlier in the list would have its already-found matches
// discarded by this same hard error. Now, an individual entry matching nothing is treated as
// "nothing here, keep looking" and only the aggregate "nothing matched at all" case (this
// test: the only entry present matches nothing) errors, with a sentinel describing that
// outcome directly instead of leaking the glob-matching implementation's own error identity.
func TestFindAllStackConfigsInPathsForStack_ErrorWrapping(t *testing.T) {
	atmosConfig := schema.AtmosConfiguration{
		StacksBaseAbsolutePath: filepath.Join(os.TempDir(), "nonexistent-stacks-dir-test"),
	}

	includeStackPaths := []string{
		filepath.Join(os.TempDir(), "nonexistent-stacks-dir-test", "**", "*.yaml"),
	}

	_, err := FindAllStackConfigsInPathsForStack(
		&atmosConfig,
		"test-stack",
		includeStackPaths,
		nil,
	)

	require.Error(t, err)

	assert.True(t, errors.Is(err, errUtils.ErrNoStackManifestsFound),
		"Error should wrap ErrNoStackManifestsFound, got: %v", err)
	assert.Contains(t, err.Error(), "`[", "the path list must be backtick-wrapped as a literal "+
		"code span so the markdown error renderer doesn't misinterpret the \"**\" glob wildcard "+
		"(a common included_paths pattern) as emphasis and corrupt the rendered output")
}

// TestFindAllStackConfigsInPathsForStack_GenuineGlobError verifies that a genuinely invalid
// glob pattern (not just "matched nothing") still aborts and surfaces the underlying error,
// rather than being tolerated the way an empty-match ErrFailedToFindImport now is post-#2867.
func TestFindAllStackConfigsInPathsForStack_GenuineGlobError(t *testing.T) {
	atmosConfig := schema.AtmosConfiguration{
		StacksBaseAbsolutePath: filepath.Join(os.TempDir(), "nonexistent-stacks-dir-badpattern"),
	}

	includeStackPaths := []string{
		filepath.Join(os.TempDir(), "nonexistent-stacks-dir-badpattern", "[invalid"),
	}

	_, err := FindAllStackConfigsInPathsForStack(
		&atmosConfig,
		"test-stack",
		includeStackPaths,
		nil,
	)

	require.Error(t, err)
	assert.False(t, errors.Is(err, errUtils.ErrNoStackManifestsFound),
		"a genuine glob syntax error must not be reported as ErrNoStackManifestsFound")
}

// TestResolveStackGlobMatches_ErrorUsesFailingPattern guards against a bug found during a
// review pass on cloudposse/atmos#2867/#2868: the original pattern-resolution loop discarded
// every pattern's own error and, once no matches were found across all of them, only ever
// retried patterns[0] to decide whether a genuine error had occurred -- silently losing a real
// error from any pattern after the first. The fixed version checks each pattern's error inline
// and reports it with that exact pattern (not a hardcoded patterns[0]) in context.
func TestResolveStackGlobMatches_ErrorUsesFailingPattern(t *testing.T) {
	dir := filepath.Join(os.TempDir(), "nonexistent-resolve-stack-glob-matches")
	atmosConfig := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir}

	// An extension is present so this exercises resolveStackGlobMatches with a single pattern
	// (no getStackFilePatterns expansion), isolating exactly which pattern the error names.
	pattern := filepath.Join(dir, "[invalid.yaml")
	_, err := resolveStackGlobMatches(atmosConfig, pattern)

	require.Error(t, err)
	assert.False(t, errors.Is(err, errUtils.ErrFailedToFindImport),
		"a genuine glob syntax error must not be reported as ErrFailedToFindImport")

	// WithContext attaches structured context via errors.WithSafeDetails (for verbose
	// render/Sentry), not errors.WithDetail -- read it back via GetAllSafeDetails.
	var contextBlob string
	for _, payload := range ckerrors.GetAllSafeDetails(err) {
		for _, d := range payload.SafeDetails {
			contextBlob += d + " "
		}
	}
	assert.Contains(t, contextBlob, pattern,
		"the error context must name the actual failing pattern, not a hardcoded patterns[0]")
}

// TestFindAllStackConfigsInPaths_ErrorWrapping verifies error wrapping in the non-stack
// variant. See TestFindAllStackConfigsInPathsForStack_ErrorWrapping above for why this is
// ErrNoStackManifestsFound rather than ErrFailedToFindImport post-#2867.
func TestFindAllStackConfigsInPaths_ErrorWrapping(t *testing.T) {
	atmosConfig := schema.AtmosConfiguration{
		StacksBaseAbsolutePath: filepath.Join(os.TempDir(), "nonexistent-stacks-dir-test2"),
	}

	includeStackPaths := []string{
		filepath.Join(os.TempDir(), "nonexistent-stacks-dir-test2", "**", "*.yaml"),
	}

	_, _, err := FindAllStackConfigsInPaths(
		&atmosConfig,
		includeStackPaths,
		nil,
	)

	require.Error(t, err)

	assert.True(t, errors.Is(err, errUtils.ErrNoStackManifestsFound),
		"Error should wrap ErrNoStackManifestsFound, got: %v", err)
	assert.Contains(t, err.Error(), "`[", "the path list must be backtick-wrapped as a literal "+
		"code span so the markdown error renderer doesn't misinterpret the \"**\" glob wildcard "+
		"(a common included_paths pattern) as emphasis and corrupt the rendered output")
}

// TestFindAllStackConfigsInPaths_GenuineGlobError is the non-stack-variant counterpart of
// TestFindAllStackConfigsInPathsForStack_GenuineGlobError above.
func TestFindAllStackConfigsInPaths_GenuineGlobError(t *testing.T) {
	atmosConfig := schema.AtmosConfiguration{
		StacksBaseAbsolutePath: filepath.Join(os.TempDir(), "nonexistent-stacks-dir-badpattern2"),
	}

	includeStackPaths := []string{
		filepath.Join(os.TempDir(), "nonexistent-stacks-dir-badpattern2", "[invalid"),
	}

	_, _, err := FindAllStackConfigsInPaths(
		&atmosConfig,
		includeStackPaths,
		nil,
	)

	require.Error(t, err)
	assert.False(t, errors.Is(err, errUtils.ErrNoStackManifestsFound),
		"a genuine glob syntax error must not be reported as ErrNoStackManifestsFound")
}

func TestStackDiscoverySelectsOnlyAtmosHCL(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{"stack.tm.hcl", "terragrunt.hcl", ".terraform.lock.hcl", "main.tfcomponent.hcl", "deploy.tfdeploy.hcl", "production.hcl", "production.atmos.hcl"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte("stack {}"), 0o600))
	}
	got, err := resolveStackGlobMatches(&schema.AtmosConfiguration{}, filepath.Join(root, "*.hcl"))
	require.NoError(t, err)
	require.Equal(t, []string{filepath.Join(root, "production.atmos.hcl")}, got)
}

func TestExtensionlessNativeStackDiscovery(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var expected []string
	for _, name := range []string{"prod.atmos.star", "dev.yaml", "test.atmos.hcl", "catalog.star", "main.hcl"} {
		path := filepath.Join(root, name)
		require.NoError(t, os.WriteFile(path, nil, 0o600))
		if name != "catalog.star" && name != "main.hcl" {
			expected = append(expected, path)
		}
	}
	got, err := resolveStackGlobMatches(&schema.AtmosConfiguration{}, filepath.Join(root, "**", "*"))
	require.NoError(t, err)
	require.ElementsMatch(t, expected, got)
}
