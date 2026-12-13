package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/tests/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const doubleHyphenWorkDir = "fixtures/scenarios/workflows"

func setupTerraformCLISandbox(t *testing.T, workDir string) *testhelpers.SandboxEnvironment {
	t.Helper()

	t.Setenv("ATMOS_CLI_CONFIG_PATH", "")
	t.Setenv("ATMOS_BASE_PATH", "")

	sandbox := createIsolatedSandbox(t, workDir)
	t.Cleanup(sandbox.Cleanup)

	for key, value := range sandbox.GetEnvironmentVariables() {
		t.Setenv(key, value)
	}

	t.Chdir(workDir)
	return sandbox
}

// TestDoubleHyphenSeparator tests that args after "--" are correctly passed through
// to the underlying terraform command without being parsed by Atmos.
// This is the fix for GitHub issue #1967.
func TestDoubleHyphenSeparator(t *testing.T) {
	ensureAtmosRunner(t)
	UseTerraformTestCLI(t)

	// Skip if there's a skip reason.
	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	tests := []struct {
		name           string
		args           []string
		shouldSucceed  bool
		outputContains string
	}{
		{
			name:           "stack before double-hyphen is parsed correctly",
			args:           []string{"terraform", "plan", "mock", "--stack", "nonprod", "--", "-input=false"},
			shouldSucceed:  false, // May still fail in environments without Terraform state.
			outputContains: `stage           = "nonprod"`,
		},
		{
			name:           "short stack flag before double-hyphen",
			args:           []string{"terraform", "plan", "mock", "-s", "nonprod", "--", "-lock=false"},
			shouldSucceed:  false,
			outputContains: `stage           = "nonprod"`,
		},
		{
			name:           "stack=value syntax before double-hyphen",
			args:           []string{"terraform", "plan", "mock", "--stack=nonprod", "--", "-no-color"},
			shouldSucceed:  false,
			outputContains: `stage           = "nonprod"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTerraformCLISandbox(t, doubleHyphenWorkDir)

			cmd := atmosRunner.Command(tt.args...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			err := cmd.Run()

			// Log output for debugging.
			t.Logf("stdout:\n%s", stdout.String())
			t.Logf("stderr:\n%s", stderr.String())

			if tt.shouldSucceed {
				assert.NoError(t, err, "command should succeed")
			}

			// The key assertion: stack should be correctly parsed.
			// We check combined output for stack-specific Terraform output.
			combinedOutput := stdout.String() + stderr.String()
			if tt.outputContains != "" {
				assert.Contains(t, strings.ToLower(combinedOutput), strings.ToLower(tt.outputContains),
					"output should prove the expected stack context")
			}

			// Ensure stack is NOT corrupted (the bug from issue #1967).
			// The bug would show the stack as something like "olidate-warnings=false"
			// instead of the actual stack value.
			assert.NotContains(t, combinedOutput, "olidate-warnings",
				"stack should not be corrupted to contain terraform flag fragments")
		})
	}
}

// TestDoubleHyphenWithConsolidateWarnings specifically tests the exact scenario
// from GitHub issue #1967 where -consolidate-warnings=false caused stack corruption.
func TestDoubleHyphenWithConsolidateWarnings(t *testing.T) {
	ensureAtmosRunner(t)
	UseTerraformTestCLI(t)

	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	setupTerraformCLISandbox(t, doubleHyphenWorkDir)

	// Read argv from the engine itself so dropping a supported flag is observable.
	engineLog := filepath.Join(t.TempDir(), "engine.log")
	t.Setenv("TF_LOG", "INFO")
	t.Setenv("TF_LOG_PATH", engineLog)

	// This is the exact command pattern from issue #1967.
	cmd := atmosRunner.Command(
		"terraform", "plan", "mock",
		"--stack", "nonprod",
		"--", "-consolidate-warnings=false",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	combinedOutput := stdout.String() + stderr.String()
	t.Logf("Output:\n%s", combinedOutput)

	if TerraformTestCommand() == "tofu" {
		require.NoError(t, err, combinedOutput)
		assert.Contains(t, combinedOutput, `stage           = "nonprod"`)
	} else {
		require.Error(t, err)
		assert.Contains(t, combinedOutput, "flag provided but not defined: -consolidate-warnings")
	}

	trace, readErr := os.ReadFile(engineLog)
	require.NoError(t, readErr)
	assert.Regexp(t, `CLI command args: \[\]string\{"plan".*"-consolidate-warnings=false"`, string(trace))

	// Verify no stack corruption occurred.
	assert.NotContains(t, combinedOutput, "olidate-warnings=false",
		"stack should not be corrupted")
	assert.NotContains(t, combinedOutput, "stack olidate",
		"stack should not contain corrupted value")
}

// TestDoubleHyphenStackNotOverwritten ensures that args after -- don't
// accidentally overwrite the stack value.
func TestDoubleHyphenStackNotOverwritten(t *testing.T) {
	ensureAtmosRunner(t)
	UseTerraformTestCLI(t)

	if skipReason != "" {
		t.Skipf("Skipping test: %s", skipReason)
	}

	setupTerraformCLISandbox(t, doubleHyphenWorkDir)

	// Test that -s after -- doesn't get parsed as the stack flag.
	cmd := atmosRunner.Command(
		"terraform", "plan", "mock",
		"--stack", "nonprod",
		"--", "-s", "wrongstack",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	_ = cmd.Run()

	combinedOutput := stdout.String() + stderr.String()
	t.Logf("Output:\n%s", combinedOutput)

	assert.Contains(t, strings.ToLower(combinedOutput), "flag provided but not defined: -s",
		"terraform should receive -s after -- as a native argument")

	// Verify the -s after -- didn't change the stack.
	assert.NotContains(t, strings.ToLower(combinedOutput), "switched to workspace \"wrongstack\"",
		"-s after -- should not affect the stack")
}
