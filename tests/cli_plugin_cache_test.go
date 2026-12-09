package tests

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errTerraformInitRetryBudgetExhausted is returned instead of starting another terraform init once
// the retry budget's deadline has passed, rather than launching one with a near-zero context
// timeout that's certain to fail immediately anyway.
var errTerraformInitRetryBudgetExhausted = errors.New("terraform init retry budget exhausted")

const (
	terraformInitTimeout       = 4 * time.Minute
	terraformCacheTrustTimeout = 1 * time.Minute
	terraformCleanTimeout      = 1 * time.Minute
	// TerraformInitRetryBudget bounds retries of a failed terraform init: it resolves provider
	// versions against the provider registry, which occasionally has a transient DNS/TLS blip on
	// CI runners (see docs/fixes/2026-09-08-terraform-plugin-cache-windows-registry-flake.md).
	// Real failures (bad config, missing provider) fail identically on every attempt and still
	// fail the test once the budget is spent; this only absorbs one-off network hiccups.
	// RunTerraformInitWithEnv caps each attempt's own context to the time remaining in this
	// budget, so each attempt uses the remaining budget instead of the full terraformInitTimeout.
	terraformInitRetryBudget = 90 * time.Second
)

// TestTerraformPluginCache verifies that Terraform provider caching works correctly.
// It runs terraform init on two components that use the same provider and verifies
// that the provider is cached in the XDG cache directory.
func TestTerraformPluginCache(t *testing.T) {
	UseTerraformTestCLI(t)
	ensureAtmosRunner(t)

	// Skip if there's a skip reason.
	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	// Create a temporary cache directory for this test.
	tmpCacheDir := t.TempDir()

	// Clear Atmos config env vars.
	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	require.NoError(t, err)
	err = os.Unsetenv("ATMOS_BASE_PATH")
	require.NoError(t, err)

	// Change to the plugin-cache test fixture.
	workDir := "fixtures/scenarios/plugin-cache"
	t.Chdir(workDir)

	// Clean up any leftover .terraform directories from previous test runs.
	cleanupTerraformDirs(t)

	// Environment variables for this test.
	envVars := map[string]string{
		"XDG_CACHE_HOME": tmpCacheDir,
	}

	// Run terraform init on component-a.
	t.Log("Running terraform init on component-a...")
	runTerraformInitWithEnv(t, "component-a", envVars)

	// Verify the plugin cache directory was created.
	pluginCacheDir := filepath.Join(tmpCacheDir, "atmos", "terraform", "plugins")
	require.DirExists(t, pluginCacheDir, "Plugin cache directory should be created")

	// Verify the null provider is in the cache.
	// The cache is keyed by the provider source address.
	nullProviderDir := filepath.Join(pluginCacheDir, pluginCacheRegistry(), "hashicorp", "null")
	require.DirExists(t, nullProviderDir, "Null provider should be cached")

	// Count provider files in cache before second init.
	cacheFilesBefore := countFilesInDir(t, pluginCacheDir)
	t.Logf("Cache files after first init: %d", cacheFilesBefore)

	// Run terraform init on component-b (uses same provider).
	t.Log("Running terraform init on component-b...")
	runTerraformInitWithEnv(t, "component-b", envVars)

	// Verify cache was reused (no new downloads).
	cacheFilesAfter := countFilesInDir(t, pluginCacheDir)
	t.Logf("Cache files after second init: %d", cacheFilesAfter)

	// The number of files should be the same - the provider wasn't downloaded again.
	assert.Equal(t, cacheFilesBefore, cacheFilesAfter,
		"Cache should be reused for second component - no new files should be added")

	// Clean up terraform directories.
	runTerraformCleanForceWithEnv(t, envVars)
}

// TestTerraformRegistryCache verifies that the native Terraform registry cache can
// be enabled through environment variables and writes provider registry artifacts
// into an explicit, stable cache location.
func TestTerraformRegistryCache(t *testing.T) {
	if (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && os.Getenv("ATMOS_TEST_TERRAFORM_REGISTRY_CACHE") != "1" {
		t.Skip("set ATMOS_TEST_TERRAFORM_REGISTRY_CACHE=1 to run the registry cache trust test on macOS/Windows")
	}

	UseTerraformTestCLI(t)
	ensureAtmosRunner(t)

	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	xdgCacheDir := t.TempDir()
	registryCacheDir := filepath.Join(t.TempDir(), "terraform-registry-cache")

	require.NoError(t, os.Unsetenv("ATMOS_CLI_CONFIG_PATH"))
	require.NoError(t, os.Unsetenv("ATMOS_BASE_PATH"))

	workDir := "fixtures/scenarios/plugin-cache"
	t.Chdir(workDir)
	cleanupTerraformDirs(t)
	t.Cleanup(func() {
		cleanupTerraformDirs(t)
		runTerraformCleanForceWithEnv(t, map[string]string{
			"XDG_CACHE_HOME": xdgCacheDir,
		})
	})

	envVars := map[string]string{
		"XDG_CACHE_HOME": xdgCacheDir,
		"ATMOS_COMPONENTS_TERRAFORM_CACHE_ENABLED":  "true",
		"ATMOS_COMPONENTS_TERRAFORM_CACHE_LOCATION": registryCacheDir,
		"ATMOS_COMPONENTS_TERRAFORM_PLUGIN_CACHE":   "false",
		"TF_PLUGIN_CACHE_DIR":                       "",
	}

	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Logf("Generating registry cache certificate on %s...", runtime.GOOS)
		stdout, stderr, err := runTerraformInitCommandWithEnv(t, "component-a", envVars, terraformInitTimeout)
		if err != nil {
			t.Logf("Initial %s cache-enabled init failed as expected before trust: %v", runtime.GOOS, err)
			assert.Contains(t, stdout+stderr, "terraform cache trust")
		}

		require.FileExists(t, filepath.Join(registryCacheDir, "tls", "proxy.pem"))
		runTerraformCacheTrustCommandWithEnv(t, "trust", envVars)
		t.Cleanup(func() {
			runTerraformCacheTrustCommandBestEffort(t, "untrust", envVars)
		})
		cleanupTerraformDirs(t)
	}

	t.Log("Running terraform init with registry cache enabled...")
	runTerraformInitWithEnv(t, "component-a", envVars)

	providerDir := filepath.Join(registryCacheDir, "providers", pluginCacheRegistry(), "hashicorp", "null")
	require.DirExists(t, providerDir, "registry cache should contain null provider artifacts")
	archives, err := filepath.Glob(filepath.Join(providerDir, "terraform-provider-null_*.zip"))
	require.NoError(t, err)
	require.NotEmpty(t, archives, "registry cache should contain the downloaded provider archive")
}

// TestTerraformPluginCacheClean verifies that `terraform clean --cache` works correctly.
func TestTerraformPluginCacheClean(t *testing.T) {
	UseTerraformTestCLI(t)
	ensureAtmosRunner(t)

	// Skip if there's a skip reason.
	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	// Create a temporary cache directory for this test.
	tmpCacheDir := t.TempDir()

	// Clear Atmos config env vars.
	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	require.NoError(t, err)
	err = os.Unsetenv("ATMOS_BASE_PATH")
	require.NoError(t, err)

	// Change to the plugin-cache test fixture.
	workDir := "fixtures/scenarios/plugin-cache"
	t.Chdir(workDir)

	// Clean up any leftover .terraform directories from previous test runs.
	cleanupTerraformDirs(t)

	// Environment variables for this test.
	envVars := map[string]string{
		"XDG_CACHE_HOME": tmpCacheDir,
	}

	// Run terraform init to populate the cache.
	t.Log("Running terraform init to populate cache...")
	runTerraformInitWithEnv(t, "component-a", envVars)

	// Verify the cache directory exists.
	pluginCacheDir := filepath.Join(tmpCacheDir, "atmos", "terraform", "plugins")
	require.DirExists(t, pluginCacheDir, "Plugin cache directory should exist")

	// Run terraform clean --cache --force.
	t.Log("Running terraform clean --cache --force...")
	cmd := atmosRunner.Command("terraform", "clean", "--cache", "--force")
	for k, v := range envVars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	t.Logf("Clean --cache output:\n%s", stdout.String())
	if err != nil {
		t.Logf("Clean --cache stderr:\n%s", stderr.String())
	}
	require.NoError(t, err, "terraform clean --cache should succeed")

	// Verify the cache directory was deleted.
	_, err = os.Stat(pluginCacheDir)
	assert.True(t, os.IsNotExist(err), "Plugin cache directory should be deleted after clean --cache")

	// Clean up terraform directories.
	runTerraformCleanForceWithEnv(t, envVars)
}

// TestTerraformPluginCacheDisabled verifies that plugin cache can be disabled.
func TestTerraformPluginCacheDisabled(t *testing.T) {
	UseTerraformTestCLI(t)
	ensureAtmosRunner(t)

	// Skip if there's a skip reason.
	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	// Create a temporary cache directory for this test.
	tmpCacheDir := t.TempDir()

	// Clear Atmos config env vars.
	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	require.NoError(t, err)
	err = os.Unsetenv("ATMOS_BASE_PATH")
	require.NoError(t, err)

	// Change to the plugin-cache test fixture.
	workDir := "fixtures/scenarios/plugin-cache"
	t.Chdir(workDir)

	// Clean up any leftover .terraform directories from previous test runs.
	cleanupTerraformDirs(t)

	// Environment variables for this test - cache disabled.
	envVars := map[string]string{
		"XDG_CACHE_HOME": tmpCacheDir,
		"ATMOS_COMPONENTS_TERRAFORM_PLUGIN_CACHE": "false",
	}

	// Run terraform init.
	t.Log("Running terraform init with cache disabled...")
	runTerraformInitWithEnv(t, "component-a", envVars)

	// Verify the plugin cache directory was NOT created (cache disabled).
	pluginCacheDir := filepath.Join(tmpCacheDir, "atmos", "terraform", "plugins")
	_, err = os.Stat(pluginCacheDir)
	assert.True(t, os.IsNotExist(err),
		"Plugin cache directory should NOT be created when cache is disabled")

	// Clean up terraform directories.
	runTerraformCleanForceWithEnv(t, envVars)
}

// TestTerraformPluginCacheUserOverride verifies that user's TF_PLUGIN_CACHE_DIR takes precedence.
func TestTerraformPluginCacheUserOverride(t *testing.T) {
	UseTerraformTestCLI(t)
	ensureAtmosRunner(t)

	// Skip if there's a skip reason.
	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	// Create temporary directories.
	tmpCacheDir := t.TempDir()
	userCacheDir := t.TempDir()

	// Clear Atmos config env vars.
	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	require.NoError(t, err)
	err = os.Unsetenv("ATMOS_BASE_PATH")
	require.NoError(t, err)

	// Change to the plugin-cache test fixture.
	workDir := "fixtures/scenarios/plugin-cache"
	t.Chdir(workDir)

	// Clean up any leftover .terraform directories from previous test runs.
	cleanupTerraformDirs(t)

	// Environment variables - user's TF_PLUGIN_CACHE_DIR takes precedence.
	envVars := map[string]string{
		"XDG_CACHE_HOME":      tmpCacheDir,
		"TF_PLUGIN_CACHE_DIR": userCacheDir,
	}

	// Run terraform init.
	t.Log("Running terraform init with user TF_PLUGIN_CACHE_DIR...")
	runTerraformInitWithEnv(t, "component-a", envVars)

	// Verify the Atmos XDG cache directory was NOT used.
	atmosCacheDir := filepath.Join(tmpCacheDir, "atmos", "terraform", "plugins")
	_, err = os.Stat(atmosCacheDir)
	assert.True(t, os.IsNotExist(err),
		"Atmos cache directory should NOT be used when user sets TF_PLUGIN_CACHE_DIR")

	// Verify the user's cache directory was used.
	nullProviderDir := filepath.Join(userCacheDir, pluginCacheRegistry(), "hashicorp", "null")
	require.DirExists(t, nullProviderDir, "User's cache directory should be used")

	// Clean up terraform directories.
	runTerraformCleanForceWithEnv(t, envVars)
}

// runTerraformInitWithEnv runs terraform init for a component with custom env vars.
// Uses the "test" stack from the plugin-cache fixture. Retries within terraformInitRetryBudget to
// absorb a transient provider registry connectivity blip rather than failing the whole
// acceptance suite on a one-off network hiccup.
func runTerraformInitWithEnv(t *testing.T, component string, envVars map[string]string) {
	t.Helper()

	// pollUntil only checks its deadline between attempts, so each attempt must itself be bounded
	// by the time remaining in the overall budget — otherwise a single blocked attempt could run
	// for the full terraformInitTimeout (4m), well past terraformInitRetryBudget (90s), and a late
	// attempt could still succeed after the budget was meant to be spent.
	deadline := time.Now().Add(terraformInitRetryBudget)
	var stdout, stderr string
	err := pollUntil(terraformInitRetryBudget, func() error {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return errTerraformInitRetryBudgetExhausted
		}
		var initErr error
		stdout, stderr, initErr = runTerraformInitCommandWithEnv(t, component, envVars, remaining)
		return initErr
	})
	if err != nil {
		t.Fatalf("Failed to run terraform init %s -s test: %v\nstdout:\n%s\nstderr:\n%s", component, err, stdout, stderr)
	}
}

func runTerraformInitCommandWithEnv(t *testing.T, component string, envVars map[string]string, timeout time.Duration) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := atmosRunner.CommandContext(ctx, "terraform", "init", component, "-s", "test", "--", "-lockfile=readonly")

	// Add custom env vars to the command.
	for k, v := range envVars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	// Log env vars for debugging.
	t.Logf("Environment variables being set: %v", envVars)
	for _, e := range cmd.Env {
		if len(e) > 0 && (e[0] == 'X' || e[0] == 'T' || e[0] == 'A' || len(e) > 3 && e[:3] == "TF_") {
			t.Logf("  CMD ENV: %s", e)
		}
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	t.Logf("Terraform init stdout:\n%s", stdout.String())
	t.Logf("Terraform init stderr:\n%s", stderr.String())
	if ctx.Err() != nil {
		t.Logf("Terraform init timed out after %s", timeout)
	}
	return stdout.String(), stderr.String(), err
}

func runTerraformCacheTrustCommandWithEnv(t *testing.T, subcommand string, envVars map[string]string) {
	t.Helper()
	stdout, stderr, err := runTerraformCacheTrustCommand(t, subcommand, envVars)
	require.NoError(t, err, "terraform cache %s stdout:\n%s\nstderr:\n%s", subcommand, stdout, stderr)
}

func runTerraformCacheTrustCommandBestEffort(t *testing.T, subcommand string, envVars map[string]string) {
	t.Helper()
	stdout, stderr, err := runTerraformCacheTrustCommand(t, subcommand, envVars)
	if err != nil {
		t.Logf("Best-effort terraform cache %s failed: %v\nstdout:\n%s\nstderr:\n%s", subcommand, err, stdout, stderr)
	}
}

func runTerraformCacheTrustCommand(t *testing.T, subcommand string, envVars map[string]string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), terraformCacheTrustTimeout)
	defer cancel()
	cmd := atmosRunner.CommandContext(ctx, "terraform", "cache", subcommand)
	for k, v := range envVars {
		if strings.HasPrefix(k, "TF_PLUGIN_CACHE") {
			continue
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	t.Logf("Terraform cache %s stdout:\n%s", subcommand, stdout.String())
	t.Logf("Terraform cache %s stderr:\n%s", subcommand, stderr.String())
	if ctx.Err() != nil {
		t.Logf("Terraform cache %s timed out after %s", subcommand, terraformCacheTrustTimeout)
	}
	return stdout.String(), stderr.String(), err
}

// runTerraformCleanForceWithEnv runs terraform clean --force with custom env vars.
func runTerraformCleanForceWithEnv(t *testing.T, envVars map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), terraformCleanTimeout)
	defer cancel()
	cmd := atmosRunner.CommandContext(ctx, "terraform", "clean", "--force")
	for k, v := range envVars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	_ = cmd.Run() // Ignore errors - cleanup is best effort.
}

// countFilesInDir counts all files recursively in a directory.
func countFilesInDir(t *testing.T, dir string) int {
	t.Helper()
	count := 0
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Logf("Warning: error walking directory %s: %v", dir, err)
	}
	return count
}

func pluginCacheRegistry() string {
	if TerraformTestCommand() == "terraform" {
		return "registry.terraform.io"
	}
	return "registry.opentofu.org"
}

// Reset downloaded providers while retaining the reviewed version and hashes.
func cleanupTerraformDirs(t *testing.T) {
	t.Helper()
	lockfile := "providers.lock.hcl"
	if TerraformTestCommand() == "terraform" {
		lockfile = "providers-terraform.lock.hcl"
	}
	lock, err := os.ReadFile(lockfile)
	require.NoError(t, err)
	componentsDir := "components/terraform"
	for _, comp := range []string{"component-a", "component-b"} {
		compDir := filepath.Join(componentsDir, comp)
		_ = os.RemoveAll(filepath.Join(compDir, ".terraform"))
		require.NoError(t, os.WriteFile(filepath.Join(compDir, ".terraform.lock.hcl"), lock, 0o644))
		_ = os.RemoveAll(filepath.Join(compDir, "test-"+comp+".terraform.tfvars.json"))
	}
}
