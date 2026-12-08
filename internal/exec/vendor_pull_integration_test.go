package exec

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendoring/install"
	"github.com/cloudposse/atmos/tests"
	"github.com/cloudposse/atmos/tests/testhelpers/gitconfigenv"
)

// TestVendorPullBasicExecution tests basic vendor pull command execution.
// It verifies the vendor2 manifest clones and filters a real, isolated Git repository.
func TestVendorPullBasicExecution(t *testing.T) {
	tests.RequireExecutable(t, "git", "basic vendor pull integration")
	expected := map[string]string{
		"main.tf":         "# local Git component\n",
		"defaults.tfvars": "enabled = true\n",
		"README.md":       "# Vendored fixture\n",
	}
	stacksPath := vendorPullBasicSandbox(t, expected)
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	// Fail immediately if the test ever regresses to a network Git transport.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Chdir(stacksPath)

	// Create command with global flags (including profile flag).
	cmd := newTestCommandWithGlobalFlags("pull")
	cmd.Short = "Pull the latest vendor configurations or dependencies"
	cmd.Long = "Pull and update vendor-specific configurations or dependencies to ensure the project has the latest required resources."
	cmd.FParseErrWhitelist = struct{ UnknownFlags bool }{UnknownFlags: false}
	cmd.Args = cobra.NoArgs
	cmd.RunE = ExecuteVendorPullCmd

	// Add vendor-specific flags.
	cmd.DisableFlagParsing = false
	cmd.PersistentFlags().StringP("component", "c", "", "Only vendor the specified component")
	cmd.PersistentFlags().StringP("type", "t", "terraform", "The type of the vendor (terraform or helmfile).")
	cmd.PersistentFlags().Bool("dry-run", false, "Simulate pulling the latest version of the specified component from the remote repository without making any changes.")
	cmd.PersistentFlags().String("tags", "", "Only vendor the components that have the specified tags")
	cmd.PersistentFlags().Bool("everything", false, "Vendor all components")

	plan, err := PlanVendorPull(cmd, nil)
	require.NoError(t, err)
	require.Len(t, plan.Packages, 1)
	assert.Equal(t, install.PkgTypeRemote, plan.Packages[0].PkgType(), "exercise Git fetch rather than local-file copying")

	// Execute the real command and verify only the selected component's included files.
	require.NoError(t, cmd.RunE(cmd, nil), "'atmos vendor pull' command should execute without error")
	target := filepath.Join(stacksPath, "components", "terraform", "github", "stargazers", "main")
	for name, want := range expected {
		contents, readErr := os.ReadFile(filepath.Join(target, name))
		require.NoError(t, readErr)
		assert.Equal(t, want, string(contents), "vendored %s", name)
	}
	assert.NoFileExists(t, filepath.Join(target, "excluded.txt"))
	assert.NoFileExists(t, filepath.Join(target, "outside.tf"))
}

// vendorPullBasicSandbox preserves the vendor2 manifest's subdirectory, version, and include patterns.
func vendorPullBasicSandbox(t *testing.T, expected map[string]string) string {
	t.Helper()
	repository := t.TempDir()
	repo, err := git.PlainInitWithOptions(repository, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	require.NoError(t, err)
	component := filepath.Join(repository, "examples", "demo-library", "github", "stargazers")
	require.NoError(t, os.MkdirAll(component, 0o755))
	for name, contents := range expected {
		require.NoError(t, os.WriteFile(filepath.Join(component, name), []byte(contents), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(component, "excluded.txt"), []byte("excluded by include patterns\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repository, "outside.tf"), []byte("outside selected subdirectory\n"), 0o644))
	tree, err := repo.Worktree()
	require.NoError(t, err)
	require.NoError(t, tree.AddWithOptions(&git.AddOptions{All: true}))
	_, err = tree.Commit("local vendor fixture", &git.CommitOptions{Author: &object.Signature{
		Name: "Atmos Test", Email: "test@example.com", When: time.Unix(1, 0),
	}})
	require.NoError(t, err)

	// Normalize Windows drive paths and URL-escape spaces before passing the mirror URL to Git.
	sourcePath := filepath.ToSlash(repository)
	if !strings.HasPrefix(sourcePath, "/") {
		sourcePath = "/" + sourcePath
	}
	source := (&url.URL{Scheme: "file", Path: sourcePath}).String()
	project := t.TempDir()
	for _, name := range []string{"atmos.yaml", "vendor.yaml"} {
		contents, readErr := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "scenarios", "vendor2", name))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(project, name), contents, 0o644))
	}
	// Keep Git's checkout independent of developer settings and Windows newline conversion.
	gitConfig := filepath.Join(t.TempDir(), "gitconfig")
	require.NoError(t, os.WriteFile(gitConfig, []byte("[core]\n\tautocrlf = false\n"), 0o644))
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// Keep the original GitHub-style manifest while redirecting only its Git transport locally.
	overrides := map[string]string{}
	gitconfigenv.Append(overrides, os.Environ(), gitconfigenv.GitConfigEntry{
		Key: "url." + source + ".insteadOf", Value: "https://github.com/cloudposse/atmos.git",
	})
	for key, value := range overrides {
		t.Setenv(key, value)
	}
	for _, name := range []string{"ATMOS_GITHUB_CLI", "ATMOS_GITHUB_TOKEN", "ATMOS_PRO_GITHUB_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(name, "")
	}
	return project
}

// TestVendorPullConfigFileProcessing tests reading and processing vendor config files.
func TestVendorPullConfigFileProcessing(t *testing.T) {
	basePath := "../../tests/fixtures/scenarios/vendor2"
	vendorConfigFile := "vendor.yaml"

	atmosConfig := schema.AtmosConfiguration{
		BasePath: basePath,
	}

	_, _, _, err := ReadAndProcessVendorConfigFile(&atmosConfig, vendorConfigFile, false)
	assert.NoError(t, err, "ReadAndProcessVendorConfigFile should execute without error")
}

// TestVendorPullFullWorkflow tests the complete vendor pull workflow including file verification.
// It verifies that vendor components are correctly pulled from various sources (git, file, OCI).
func TestVendorPullFullWorkflow(t *testing.T) {
	// Skip long tests in short mode (this test requires network I/O and OCI pulls)
	tests.SkipIfShort(t)

	// Check for GitHub access with rate limit check.
	rateLimits := tests.RequireGitHubAccess(t)
	if rateLimits != nil && rateLimits.Remaining < 20 {
		t.Skipf("Insufficient GitHub API requests remaining (%d). Test may require ~20 requests.", rateLimits.Remaining)
	}

	// Check for OCI authentication (GitHub token) for pulling images from ghcr.io.
	tests.RequireOCIAuthentication(t)

	// Run against a private copy of the scenario rather than the shared, git-tracked fixture
	// directly: tests/test-cases/vendor-test.yaml's "atmos_vendor_pull" acceptance test targets
	// the same directory, and on Windows CI the "tests" and "internal/exec" packages run
	// concurrently (internal/ci/acceptance/run.go's runWindowsShard), so both were racing to
	// write/clean up the same component paths.
	workDir := vendorPullWorkflowSandbox(t, "../../tests/fixtures/scenarios/vendor")
	t.Chdir(workDir)

	// Set up vendor pull command with global flags.
	cmd := newTestCommandWithGlobalFlags("pull")

	flags := cmd.Flags()
	flags.String("component", "", "")
	flags.String("tags", "", "")
	flags.Bool("dry-run", false, "")
	flags.Bool("everything", false, "")

	// Test 1: Execute vendor pull and verify files are created.
	err := ExecuteVendorPullCommand(cmd, []string{})
	require.NoError(t, err, "Failed to execute vendor pull command")

	expectedFiles := []string{
		"./components/terraform/github/stargazers/main/main.tf",
		"./components/terraform/github/stargazers/main/outputs.tf",
		"./components/terraform/github/stargazers/main/providers.tf",
		"./components/terraform/github/stargazers/main/variables.tf",
		"./components/terraform/github/stargazers/main/versions.tf",
		"./components/terraform/github/stargazers/main/README.md",
		"./components/terraform/test-components/main/main.tf",
		"./components/terraform/test-components/main/README.md",
		"./components/terraform/weather/main/main.tf",
		"./components/terraform/weather/main/outputs.tf",
		"./components/terraform/weather/main/providers.tf",
		"./components/terraform/weather/main/variables.tf",
		"./components/terraform/weather/main/versions.tf",
		"./components/terraform/weather/main/README.md",
		"./components/terraform/myapp2/main.tf",
		"./components/terraform/myapp2/README.md",
		"./components/terraform/myapp1/main.tf",
		"./components/terraform/myapp1/README.md",
	}

	// Verify all expected files exist.
	for _, file := range expectedFiles {
		assert.FileExists(t, file, "Expected file should exist: %s", file)
	}

	// No manual cleanup needed: workDir is a t.TempDir() copy, removed automatically
	// (along with everything vendor pull wrote under it) when the test ends.

	// Test 2: Dry-run flag should not fail.
	err = flags.Set("dry-run", "true")
	require.NoError(t, err, "Failed to set dry-run flag")

	err = ExecuteVendorPullCommand(cmd, []string{})
	require.NoError(t, err, "Dry run should execute without error")

	// Test 3: Tag filtering should work.
	err = flags.Set("dry-run", "false")
	require.NoError(t, err, "Failed to reset dry-run flag")

	err = flags.Set("tags", "demo")
	require.NoError(t, err, "Failed to set tags flag")

	err = ExecuteVendorPullCommand(cmd, []string{})
	require.NoError(t, err, "Tag filtering should execute without error")
}

// vendorBasePathFixture writes an Atmos project where atmos.yaml and vendor.yaml live in a `config`
// subdirectory while `base_path` points at the project root, and returns the project root.
// This is the layout from https://github.com/cloudposse/atmos/issues/2409.
func vendorBasePathFixture(t *testing.T) string {
	t.Helper()

	// Resolve symlinks (macOS maps /var to /private/var) so the paths written into atmos.yaml match
	// the paths the assertions stat.
	tempDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	configDir := filepath.Join(tempDir, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	// Vendor from a local directory so the test needs no network access.
	sourceDir := filepath.Join(tempDir, "source", "mock")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte("# mock component\n"), 0o644))

	// Forward slashes keep the YAML valid on Windows, where an absolute path contains backslashes.
	atmosYAML := fmt.Sprintf(`base_path: "%s"

vendor:
  base_path: "config/vendor.yaml"

components:
  terraform:
    base_path: "components/terraform"

stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"

logs:
  level: Info
`, filepath.ToSlash(tempDir))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "atmos.yaml"), []byte(atmosYAML), 0o644))

	vendorYAML := fmt.Sprintf(`apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: vendor-base-path
  description: Vendor manifest stored next to atmos.yaml, outside the project root
spec:
  sources:
    - component: "mock"
      source: "%s"
      version: "1.0.0"
      targets:
        - "components/terraform/{{ .Component }}"
      included_paths:
        - "**/*.tf"
`, filepath.ToSlash(sourceDir))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "vendor.yaml"), []byte(vendorYAML), 0o644))

	return tempDir
}

// newVendorPullTestCmd builds a `vendor pull` command with the flags ExecuteVendorPullCommand reads.
func newVendorPullTestCmd() *cobra.Command {
	cmd := newTestCommandWithGlobalFlags("pull")

	flags := cmd.Flags()
	flags.String("component", "", "")
	flags.String("stack", "", "")
	flags.String("tags", "", "")
	flags.Bool("dry-run", false, "")
	flags.Bool("everything", false, "")

	return cmd
}

// TestVendorPullTargetsResolveAgainstBasePath verifies that when Atmos locates vendor.yaml through
// the `vendor.base_path` setting in atmos.yaml, relative `targets` resolve against the Atmos
// `base_path` instead of the directory holding vendor.yaml.
// Regression test for https://github.com/cloudposse/atmos/issues/2409.
func TestVendorPullTargetsResolveAgainstBasePath(t *testing.T) {
	tempDir := vendorBasePathFixture(t)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", filepath.Join(tempDir, "config"))

	err := ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{})
	require.NoError(t, err, "'atmos vendor pull' should execute without error")

	// The artifact lands under `base_path`, where `components.terraform.base_path` points.
	assert.FileExists(t, filepath.Join(tempDir, "components", "terraform", "mock", "main.tf"),
		"vendored component should be written relative to the Atmos base path")

	// And not next to vendor.yaml, which is what issue #2409 reported.
	assert.NoDirExists(t, filepath.Join(tempDir, "config", "components"),
		"vendored component should not be written next to vendor.yaml")
}

// editionBeforeVendorPathAnchors pins a project to the day before the vendor.relative_path_anchors
// journal entry, selecting the root-manifest anchors earlier releases used.
const editionBeforeVendorPathAnchors = "2026-12-03"

// pinEdition appends an edition pin to an atmos.yaml written by a fixture.
func pinEdition(t *testing.T, atmosYAMLPath, pin string) {
	t.Helper()
	f, err := os.OpenFile(atmosYAMLPath, os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = fmt.Fprintf(f, "\nedition: %q\n", pin)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// TestVendorPullTargetsEarlierEditionKeepsManifestDirectory verifies the edition gate on the #2409
// layout: a project pinned before vendor.relative_path_anchors keeps vendoring next to the manifest,
// exactly as it did before the fix, so upgrading Atmos alone does not move its artifacts.
func TestVendorPullTargetsEarlierEditionKeepsManifestDirectory(t *testing.T) {
	tempDir := vendorBasePathFixture(t)
	configDir := filepath.Join(tempDir, "config")
	pinEdition(t, filepath.Join(configDir, "atmos.yaml"), editionBeforeVendorPathAnchors)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", configDir)

	require.NoError(t, ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{}),
		"'atmos vendor pull' should execute without error")

	assert.FileExists(t, filepath.Join(configDir, "components", "terraform", "mock", "main.tf"),
		"an earlier edition should keep resolving relative targets against the manifest directory")
	assert.NoDirExists(t, filepath.Join(tempDir, "components"),
		"an earlier edition should not resolve relative targets against the Atmos base path")
}

// TestVendorPullTargetsRelativeToManifestWithoutVendorBasePath verifies the negative path: without
// `vendor.base_path` in atmos.yaml the manifest is discovered next to the working directory, so
// relative targets keep resolving against the manifest's own directory.
func TestVendorPullTargetsRelativeToManifestWithoutVendorBasePath(t *testing.T) {
	tempDir := vendorBasePathFixture(t)
	configDir := filepath.Join(tempDir, "config")

	// Drop the `vendor.base_path` setting, leaving vendor.yaml to be discovered in the working
	// directory instead.
	atmosYAML := fmt.Sprintf(`base_path: "%s"

components:
  terraform:
    base_path: "components/terraform"

stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"

logs:
  level: Info
`, filepath.ToSlash(tempDir))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "atmos.yaml"), []byte(atmosYAML), 0o644))

	// Run from the config directory, where vendor.yaml lives.
	t.Chdir(configDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", configDir)

	err := ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{})
	require.NoError(t, err, "'atmos vendor pull' should execute without error")

	assert.FileExists(t, filepath.Join(configDir, "components", "terraform", "mock", "main.tf"),
		"vendored component should be written relative to the vendor manifest")
	assert.NoDirExists(t, filepath.Join(tempDir, "components"),
		"vendored component should not be written relative to the Atmos base path")
}

// TestVendorPullImportedManifestAnchorsItsOwnLocalSources verifies that a relative local `source`
// declared in an imported manifest resolves against that manifest's own directory, not against the
// root manifest that imported it. Covers a chain of nested imports, each declaring a local source
// relative to itself from a different depth.
func TestVendorPullImportedManifestAnchorsItsOwnLocalSources(t *testing.T) {
	tempDir := importedManifestsFixture(t)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", tempDir)

	require.NoError(t, ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{}),
		"'atmos vendor pull' should execute without error")

	// Every source resolved against its own manifest, so each component carries that manifest's
	// marker file content rather than another manifest's.
	for _, name := range []string{"root", "mid", "nested"} {
		vendored := filepath.Join(tempDir, "components", "terraform", name, "main.tf")
		content, readErr := os.ReadFile(vendored)
		require.NoError(t, readErr, "component %q should have been vendored from its declaring manifest", name)
		assert.Equal(t, "# "+name+"\n", string(content),
			"component %q was vendored from the wrong local-src directory", name)
	}

	// Targets stay anchored to the root manifest for every source regardless of import depth, so
	// nothing lands beside an imported manifest.
	assert.NoDirExists(t, filepath.Join(tempDir, "vendor", "components"))
	assert.NoDirExists(t, filepath.Join(tempDir, "vendor", "nested", "components"))
}

// TestVendorPullImportedManifestEarlierEditionAnchorsToRoot verifies the edition gate for sources: a
// project pinned before vendor.relative_path_anchors keeps resolving every relative local source,
// imported or not, against the root manifest's directory, as earlier releases did.
func TestVendorPullImportedManifestEarlierEditionAnchorsToRoot(t *testing.T) {
	tempDir := importedManifestsFixture(t)
	pinEdition(t, filepath.Join(tempDir, "atmos.yaml"), editionBeforeVendorPathAnchors)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", tempDir)

	require.NoError(t, ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{}),
		"'atmos vendor pull' should execute without error")

	for _, name := range []string{"root", "mid", "nested"} {
		content, readErr := os.ReadFile(filepath.Join(tempDir, "components", "terraform", name, "main.tf"))
		require.NoError(t, readErr, "component %q should have been vendored", name)
		assert.Equal(t, "# root\n", string(content),
			"an earlier edition should resolve component %q's source against the root manifest", name)
	}
}

// importedManifestsFixture writes a project with a chain of nested vendor imports at three depths.
// Each manifest vendors a sibling "local-src" directory whose marker file names the manifest, so the
// vendored content shows which directory a source was anchored to. Returns the project root.
func importedManifestsFixture(t *testing.T) string {
	t.Helper()

	tempDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	// Each manifest sits at a different depth and vendors a sibling directory named "local-src",
	// so anchoring to the root manifest instead of the declaring manifest cannot accidentally pass.
	manifestDirs := map[string]string{
		"root":   tempDir,
		"mid":    filepath.Join(tempDir, "vendor"),
		"nested": filepath.Join(tempDir, "vendor", "nested"),
	}
	for name, dir := range manifestDirs {
		srcDir := filepath.Join(dir, "local-src")
		require.NoError(t, os.MkdirAll(srcDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(srcDir, "main.tf"),
			[]byte("# "+name+"\n"), 0o644))
	}

	atmosYAML := fmt.Sprintf(`base_path: "%s"

components:
  terraform:
    base_path: "components/terraform"

stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"

logs:
  level: Info
`, filepath.ToSlash(tempDir))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "atmos.yaml"), []byte(atmosYAML), 0o644))

	// manifest renders a vendor manifest that imports `imports` and declares one source pointing at
	// its own sibling "local-src" directory.
	manifest := func(name, imports string) string {
		return fmt.Sprintf(`apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: %[1]s
spec:
  imports: [%[2]s]
  sources:
    - component: "%[1]s"
      source: "./local-src"
      version: "1.0.0"
      targets:
        - "components/terraform/{{ .Component }}"
      included_paths:
        - "**/*.tf"
`, name, imports)
	}

	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "vendor.yaml"),
		[]byte(manifest("root", `"vendor/mid.yaml"`)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "vendor", "mid.yaml"),
		[]byte(manifest("mid", `"vendor/nested/deep.yaml"`)), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "vendor", "nested", "deep.yaml"),
		[]byte(manifest("nested", "")), 0o644))

	return tempDir
}

// TestVendorPullDirectoryVendorBasePathKeepsRootAnchor covers a directory-valued `vendor.base_path`:
// every manifest file in that directory is a root manifest, so its relative local sources keep
// resolving against the directory's parent, as before. An import declared from one of them still
// anchors to the imported manifest.
func TestVendorPullDirectoryVendorBasePathKeepsRootAnchor(t *testing.T) {
	tempDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	writeFile := func(rel, content string) {
		path := filepath.Join(tempDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}

	// Two candidate source trees, so resolving against the wrong directory vendors the wrong file
	// (or fails) instead of passing by accident.
	writeFile("src/vpc/main.tf", "# project src\n")
	writeFile("vendor/src/vpc/main.tf", "# vendor dir src\n")
	writeFile("imports/local-src/main.tf", "# imported manifest src\n")

	writeFile("atmos.yaml", fmt.Sprintf(`base_path: "%s"

vendor:
  base_path: "vendor"

components:
  terraform:
    base_path: "components/terraform"

stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"

logs:
  level: Info
`, filepath.ToSlash(tempDir)))

	writeFile("vendor/vpc.yaml", `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: vpc
spec:
  imports: ["imports/extra.yaml"]
  sources:
    - component: "vpc"
      source: "src/vpc"
      version: "1.0.0"
      targets:
        - "components/terraform/{{ .Component }}"
      included_paths:
        - "**/*.tf"
`)
	writeFile("imports/extra.yaml", `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: extra
spec:
  sources:
    - component: "extra"
      source: "./local-src"
      version: "1.0.0"
      targets:
        - "components/terraform/{{ .Component }}"
      included_paths:
        - "**/*.tf"
`)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", tempDir)

	require.NoError(t, ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{}),
		"'atmos vendor pull' should execute without error")

	vpc, err := os.ReadFile(filepath.Join(tempDir, "components", "terraform", "vpc", "main.tf"))
	require.NoError(t, err)
	assert.Equal(t, "# project src\n", string(vpc),
		"a manifest in a vendor.base_path directory should resolve src/vpc against the directory's parent")

	extra, err := os.ReadFile(filepath.Join(tempDir, "components", "terraform", "extra", "main.tf"))
	require.NoError(t, err)
	assert.Equal(t, "# imported manifest src\n", string(extra),
		"an imported manifest should resolve ./local-src against its own directory")
}

// vendorPullWorkflowSandbox copies the vendor scenario's config (atmos.yaml, vendor.yaml, and the
// imported vendor/vendor2.yaml) from srcDir into a private t.TempDir(), rewriting vendor.yaml's two
// local-filesystem source references to absolute paths. Those sources are resolved relative to
// wherever vendor.yaml physically lives on disk (internal/exec/vendor_utils.go's
// vendorConfigFilePath), so copying the file verbatim to an arbitrary temp directory would break
// them; an already-absolute source path is instead returned as-is by pkg/utils.JoinPath. Returns
// the sandbox directory to run the test from.
func vendorPullWorkflowSandbox(t *testing.T, srcDir string) string {
	t.Helper()

	mockComponentPath, err := filepath.Abs(filepath.Join(srcDir, "..", "..", "components", "terraform", "mock"))
	require.NoError(t, err, "Failed to resolve absolute path to the shared mock component fixture")
	// Embed as forward slashes: on Windows filepath.Abs returns backslashes, and a raw
	// backslash inside a double-quoted YAML string is parsed as an escape sequence
	// ("yaml: line N: found unknown escape character"). Forward slashes parse fine in YAML
	// and are accepted by Go's path/filesystem functions on Windows too.
	mockComponentURI := filepath.ToSlash(mockComponentPath)

	dstDir := t.TempDir()

	atmosYAML, err := os.ReadFile(filepath.Join(srcDir, "atmos.yaml"))
	require.NoError(t, err, "Failed to read atmos.yaml fixture")
	require.NoError(t, os.WriteFile(filepath.Join(dstDir, "atmos.yaml"), atmosYAML, 0o644), "Failed to write atmos.yaml copy")

	vendorYAML, err := os.ReadFile(filepath.Join(srcDir, "vendor.yaml"))
	require.NoError(t, err, "Failed to read vendor.yaml fixture")
	rewritten := strings.ReplaceAll(string(vendorYAML), "../../../fixtures/components/terraform/mock", mockComponentURI)
	require.NoError(t, os.WriteFile(filepath.Join(dstDir, "vendor.yaml"), []byte(rewritten), 0o644), "Failed to write vendor.yaml copy")

	vendor2YAML, err := os.ReadFile(filepath.Join(srcDir, "vendor", "vendor2.yaml"))
	require.NoError(t, err, "Failed to read vendor/vendor2.yaml fixture")
	require.NoError(t, os.MkdirAll(filepath.Join(dstDir, "vendor"), 0o755), "Failed to create vendor subdirectory")
	require.NoError(t, os.WriteFile(filepath.Join(dstDir, "vendor", "vendor2.yaml"), vendor2YAML, 0o644), "Failed to write vendor2.yaml copy")

	return dstDir
}

// TestVendorPullTripleSlashNormalization tests end-to-end triple-slash URI normalization.
// This complements the unit tests with integration-level verification.
func TestVendorPullTripleSlashNormalization(t *testing.T) {
	// Check for GitHub access with rate limit check.
	rateLimits := tests.RequireGitHubAccess(t)
	if rateLimits != nil && rateLimits.Remaining < 10 {
		t.Skipf("Insufficient GitHub API requests remaining (%d). Test may require ~10 requests.", rateLimits.Remaining)
	}

	// Use t.Setenv for automatic cleanup.
	t.Setenv("ATMOS_LOGS_LEVEL", "Debug")

	// Change to test directory.
	testDir := "../../tests/fixtures/scenarios/vendor-triple-slash"
	t.Chdir(testDir)
	t.Cleanup(func() { _ = os.Remove("vendor.lock.yaml") })

	// Set up command with global flags.
	cmd := newTestCommandWithGlobalFlags("pull")

	flags := cmd.Flags()
	flags.String("component", "s3-bucket", "")
	flags.String("tags", "", "")
	flags.Bool("dry-run", false, "")
	flags.Bool("everything", false, "")

	// Execute vendor pull command.
	err := ExecuteVendorPullCommand(cmd, []string{})
	require.NoError(t, err, "Vendor pull command with triple-slash URI should execute without error")

	// Verify target directory was created.
	targetDir := filepath.Join("components", "terraform", "s3-bucket")
	assert.DirExists(t, targetDir, "Target directory should be created")

	// Verify expected files were pulled.
	expectedFiles := []string{
		filepath.Join(targetDir, "main.tf"),
		filepath.Join(targetDir, "outputs.tf"),
		filepath.Join(targetDir, "variables.tf"),
		filepath.Join(targetDir, "versions.tf"),
		filepath.Join(targetDir, "README.md"),
		filepath.Join(targetDir, "LICENSE"),
	}

	for _, file := range expectedFiles {
		assert.FileExists(t, file, "File should be pulled from repository: %s", file)
	}

	// Clean up.
	t.Cleanup(func() {
		os.RemoveAll(targetDir)
	})
}

// TestVendorPullDirectoryVendorBasePathEarlierEdition verifies the earlier-edition anchor when
// `vendor.base_path` names a directory: relative targets resolve against the directory's parent
// (filepath.Dir of the configured path), not against the directory holding the manifest files and
// not against the Atmos base_path. The directory sits two levels deep so all three differ.
func TestVendorPullDirectoryVendorBasePathEarlierEdition(t *testing.T) {
	tempDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	writeFile := func(rel, content string) {
		path := filepath.Join(tempDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}

	writeFile("config/src/vpc/main.tf", "# config src\n")
	writeFile("atmos.yaml", fmt.Sprintf(`base_path: "%s"

vendor:
  base_path: "config/vendor"

components:
  terraform:
    base_path: "components/terraform"

stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"

logs:
  level: Info
`, filepath.ToSlash(tempDir)))
	pinEdition(t, filepath.Join(tempDir, "atmos.yaml"), editionBeforeVendorPathAnchors)

	writeFile("config/vendor/vpc.yaml", `apiVersion: atmos/v1
kind: AtmosVendorConfig
metadata:
  name: vpc
spec:
  sources:
    - component: "vpc"
      source: "src/vpc"
      version: "1.0.0"
      targets:
        - "components/terraform/{{ .Component }}"
      included_paths:
        - "**/*.tf"
`)

	t.Chdir(tempDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", tempDir)

	require.NoError(t, ExecuteVendorPullCommand(newVendorPullTestCmd(), []string{}),
		"'atmos vendor pull' should execute without error")

	vpc, err := os.ReadFile(filepath.Join(tempDir, "config", "components", "terraform", "vpc", "main.tf"))
	require.NoError(t, err, "an earlier edition should vendor relative to the parent of the vendor.base_path directory")
	assert.Equal(t, "# config src\n", string(vpc))
	assert.NoDirExists(t, filepath.Join(tempDir, "components", "terraform", "vpc"),
		"an earlier edition should not vendor relative to the Atmos base_path")
	assert.NoDirExists(t, filepath.Join(tempDir, "config", "vendor", "components"),
		"an earlier edition should not vendor relative to the vendor.base_path directory itself")
}
