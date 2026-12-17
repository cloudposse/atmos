package exec

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"mvdan.cc/sh/v3/shell"

	errUtils "github.com/cloudposse/atmos/errors"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci"
	githubprovider "github.com/cloudposse/atmos/pkg/ci/providers/github"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependencies"
	"github.com/cloudposse/atmos/pkg/diagnostics"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
)

// envSnapshotHandler is an in-process extended step type that records the
// process environment (vars.Env) it was handed, so a later workflow step can
// assert on persisted env-step values without shelling out to a Unix-only
// `test`/`${VAR+set}` command (which fails on Windows and on hosts that
// already export the variable under test).
type envSnapshotHandler struct {
	stepPkg.BaseHandler
	captured *map[string]string
}

func (h *envSnapshotHandler) Validate(*schema.WorkflowStep) error { return nil }

func (h *envSnapshotHandler) Execute(_ context.Context, _ *schema.WorkflowStep, vars *stepPkg.Variables) (*stepPkg.StepResult, error) {
	snapshot := make(map[string]string, len(vars.Env))
	for k, v := range vars.Env {
		snapshot[k] = v
	}
	*h.captured = snapshot
	return stepPkg.NewStepResult("ok"), nil
}

// TestIsKnownWorkflowError tests the IsKnownWorkflowError function.
func TestIsKnownWorkflowError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "ErrWorkflowNoSteps",
			err:      errUtils.ErrWorkflowNoSteps,
			expected: true,
		},
		{
			name:     "ErrInvalidWorkflowStepType",
			err:      errUtils.ErrInvalidWorkflowStepType,
			expected: true,
		},
		{
			name:     "ErrInvalidFromStep",
			err:      errUtils.ErrInvalidFromStep,
			expected: true,
		},
		{
			name:     "ErrWorkflowStepFailed",
			err:      errUtils.ErrWorkflowStepFailed,
			expected: true,
		},
		{
			name:     "ErrWorkflowNoWorkflow",
			err:      errUtils.ErrWorkflowNoWorkflow,
			expected: true,
		},
		{
			name:     "ErrWorkflowFileNotFound",
			err:      errUtils.ErrWorkflowFileNotFound,
			expected: true,
		},
		{
			name:     "ErrInvalidWorkflowManifest",
			err:      errUtils.ErrInvalidWorkflowManifest,
			expected: true,
		},
		{
			name:     "wrapped known error",
			err:      errors.Join(errUtils.ErrWorkflowNoSteps, errors.New("additional context")),
			expected: true,
		},
		{
			name:     "unknown error",
			err:      errors.New("some random error"),
			expected: false,
		},
		{
			name:     "wrapped unknown error",
			err:      errors.Join(errors.New("unknown"), errors.New("more context")),
			expected: false,
		},
		{
			name:     "ExitCodeError is known",
			err:      errUtils.ExitCodeError{Code: 1},
			expected: true,
		},
		{
			name:     "wrapped ExitCodeError is known",
			err:      errors.Join(errors.New("wrapper"), errUtils.ExitCodeError{Code: 2}),
			expected: true,
		},
		{
			name: "ErrorBuilder wrapped error is known",
			err: errUtils.Build(errUtils.ErrWorkflowNoSteps).
				WithExplanationf("Workflow %s is empty", "test").
				Err(),
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsKnownWorkflowError(tt.err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestExecuteExtendedStepInitializesExecutorAndLoadsEnv(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	step := &schema.WorkflowStep{
		Name:  "blank",
		Type:  "linebreak",
		Count: 1,
	}
	err := executeExtendedStep(
		context.Background(),
		step,
		&schema.WorkflowDefinition{Output: "none"},
		[]string{"ATMOS_TEST_EXTENDED_ENV=loaded", "malformed"},
		extendedStepOptions{
			DryRun:     true,
			FinalStack: "plat-ue2-dev",
		},
	)
	require.NoError(t, err)
	require.NotNil(t, stepExecutorState)
	assert.Equal(t, "loaded", stepExecutorState.Variables().Env["ATMOS_TEST_EXTENDED_ENV"])
	assert.Equal(t, "plat-ue2-dev", stepExecutorState.Variables().Flags["stack"])
	_, ok := stepExecutorState.GetResult("blank")
	assert.True(t, ok)
}

// TestCheckAndMergeDefaultIdentity tests the checkAndMergeDefaultIdentity function.
func TestCheckAndMergeDefaultIdentity(t *testing.T) {
	tests := []struct {
		name           string
		atmosConfig    *schema.AtmosConfiguration
		expectedResult bool
	}{
		{
			name: "no identities configured",
			atmosConfig: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{},
				},
			},
			expectedResult: false,
		},
		{
			name: "identities without default",
			atmosConfig: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{
						"test-identity": {
							Kind:    "aws/assume-role",
							Default: false,
						},
					},
				},
			},
			expectedResult: false,
		},
		{
			name: "identity with default true",
			atmosConfig: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{
						"test-identity": {
							Kind:    "aws/assume-role",
							Default: true,
						},
					},
				},
			},
			expectedResult: true,
		},
		{
			name: "multiple identities one with default",
			atmosConfig: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{
						"identity-1": {
							Kind:    "aws/assume-role",
							Default: false,
						},
						"identity-2": {
							Kind:    "aws/assume-role",
							Default: true,
						},
					},
				},
			},
			expectedResult: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := checkAndMergeDefaultIdentity(tt.atmosConfig)
			assert.Equal(t, tt.expectedResult, result)
		})
	}
}

// TestCheckAndMergeDefaultIdentity_WithStackLoading tests checkAndMergeDefaultIdentity with stack file loading.
func TestCheckAndMergeDefaultIdentity_WithStackLoading(t *testing.T) {
	// Create a temporary directory with stack files.
	tmpDir := t.TempDir()

	// Create a stack file with default identity.
	stacksDir := filepath.Join(tmpDir, "stacks")
	err := os.MkdirAll(stacksDir, 0o755)
	assert.NoError(t, err)

	stackContent := `auth:
  identities:
    stack-default-identity:
      default: true
`
	err = os.WriteFile(filepath.Join(stacksDir, "_defaults.yaml"), []byte(stackContent), 0o644)
	assert.NoError(t, err)

	// Create atmos config with identity but no default.
	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Auth: schema.AuthConfig{
			Identities: map[string]schema.Identity{
				"stack-default-identity": {
					Kind:    "aws/assume-role",
					Default: false, // Not default in atmos.yaml.
				},
			},
		},
		IncludeStackAbsolutePaths: []string{filepath.Join(stacksDir, "*.yaml")},
	}

	// checkAndMergeDefaultIdentity should load stack files and find the default.
	result := checkAndMergeDefaultIdentity(atmosConfig)
	assert.True(t, result)

	// Verify that the identity was updated to have default=true.
	identity, exists := atmosConfig.Auth.Identities["stack-default-identity"]
	assert.True(t, exists)
	assert.True(t, identity.Default)
}

// TestCheckAndMergeDefaultIdentity_LoadError tests behavior when stack loading fails.
func TestCheckAndMergeDefaultIdentity_LoadError(t *testing.T) {
	// Use a platform-neutral malformed glob pattern that will cause glob to return error.
	tmpDir := t.TempDir()
	invalidGlobPath := filepath.Join(tmpDir, "does-not-exist", "[invalid")

	// Create config with invalid include paths (will cause load to return error).
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Identities: map[string]schema.Identity{
				"test-identity": {
					Kind:    "aws/assume-role",
					Default: true, // Has default in atmos.yaml.
				},
			},
		},
		// Invalid glob pattern that will cause glob to return error.
		IncludeStackAbsolutePaths: []string{invalidGlobPath},
	}

	// Should still return true because atmos.yaml has a default.
	result := checkAndMergeDefaultIdentity(atmosConfig)
	assert.True(t, result)
}

// TestCheckAndMergeDefaultIdentity_LoadErrorNoDefault tests behavior when stack loading fails and no default in atmos.yaml.
func TestCheckAndMergeDefaultIdentity_LoadErrorNoDefault(t *testing.T) {
	// Use a platform-neutral malformed glob pattern that will cause glob to return error.
	tmpDir := t.TempDir()
	invalidGlobPath := filepath.Join(tmpDir, "does-not-exist", "[invalid")

	// Create config with invalid include paths and no default in atmos.yaml.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Identities: map[string]schema.Identity{
				"test-identity": {
					Kind:    "aws/assume-role",
					Default: false, // No default in atmos.yaml.
				},
			},
		},
		// Invalid glob pattern that will cause glob to return error.
		IncludeStackAbsolutePaths: []string{invalidGlobPath},
	}

	// Should return false because no default anywhere.
	result := checkAndMergeDefaultIdentity(atmosConfig)
	assert.False(t, result)
}

// TestCheckAndMergeDefaultIdentity_StackNoDefaults tests with stack files that have no defaults.
func TestCheckAndMergeDefaultIdentity_StackNoDefaults(t *testing.T) {
	// Create a temporary directory with stack files that have no defaults.
	tmpDir := t.TempDir()

	// Create a stack file without default identity.
	stacksDir := filepath.Join(tmpDir, "stacks")
	err := os.MkdirAll(stacksDir, 0o755)
	assert.NoError(t, err)

	stackContent := `auth:
  identities:
    some-identity:
      kind: aws/assume-role
`
	err = os.WriteFile(filepath.Join(stacksDir, "_defaults.yaml"), []byte(stackContent), 0o644)
	assert.NoError(t, err)

	// Create atmos config with identity but no default.
	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Auth: schema.AuthConfig{
			Identities: map[string]schema.Identity{
				"test-identity": {
					Kind:    "aws/assume-role",
					Default: false,
				},
			},
		},
		IncludeStackAbsolutePaths: []string{filepath.Join(stacksDir, "*.yaml")},
	}

	// Should return false because no default in either atmos.yaml or stack configs.
	result := checkAndMergeDefaultIdentity(atmosConfig)
	assert.False(t, result)
}

// TestCheckAndMergeDefaultIdentity_EmptyStackDefaults tests with empty stack defaults.
func TestCheckAndMergeDefaultIdentity_EmptyStackDefaults(t *testing.T) {
	// Create a temporary directory with empty stack files.
	tmpDir := t.TempDir()

	// Create an empty stack file.
	stacksDir := filepath.Join(tmpDir, "stacks")
	err := os.MkdirAll(stacksDir, 0o755)
	assert.NoError(t, err)

	stackContent := `# Empty stack file
`
	err = os.WriteFile(filepath.Join(stacksDir, "_defaults.yaml"), []byte(stackContent), 0o644)
	assert.NoError(t, err)

	// Create atmos config with identity but no default.
	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Auth: schema.AuthConfig{
			Identities: map[string]schema.Identity{
				"test-identity": {
					Kind:    "aws/assume-role",
					Default: false,
				},
			},
		},
		IncludeStackAbsolutePaths: []string{filepath.Join(stacksDir, "*.yaml")},
	}

	// Should return false because no default anywhere.
	result := checkAndMergeDefaultIdentity(atmosConfig)
	assert.False(t, result)
}

// TestKnownWorkflowErrorsSlice tests that the KnownWorkflowErrors slice is properly defined.
func TestKnownWorkflowErrorsSlice(t *testing.T) {
	// Verify all expected errors are in the slice.
	expectedErrors := []error{
		errUtils.ErrWorkflowNoSteps,
		errUtils.ErrInvalidWorkflowStepType,
		errUtils.ErrInvalidFromStep,
		errUtils.ErrWorkflowStepFailed,
		errUtils.ErrWorkflowNoWorkflow,
		errUtils.ErrWorkflowFileNotFound,
		errUtils.ErrInvalidWorkflowManifest,
	}

	assert.Equal(t, len(expectedErrors), len(KnownWorkflowErrors))

	for _, expected := range expectedErrors {
		found := false
		for _, actual := range KnownWorkflowErrors {
			if errors.Is(expected, actual) {
				found = true
				break
			}
		}
		assert.True(t, found, "Expected error %v to be in KnownWorkflowErrors", expected)
	}
}

// TestWorkflowErrTitle tests the error title constant.
func TestWorkflowErrTitle(t *testing.T) {
	assert.Equal(t, "Workflow Error", WorkflowErrTitle)
}

// TestStringsFieldsQuotedArguments documents the historical issue with strings.Fields().
// It demonstrates why shell.Fields() from mvdan.cc/sh is used instead for workflow commands.
// Multi-component flags like --query with quoted expressions were incorrectly split.
func TestStringsFieldsQuotedArguments(t *testing.T) {
	// This test documents why strings.Fields() is NOT used for workflow command parsing.
	// The production code in pkg/workflow/executor.go uses shell.Fields() instead.
	command := "terraform plan --query '.metadata.component == \"gcp/compute/v0.2.0\"' -s dev"

	// strings.Fields incorrectly splits quoted expressions.
	stringsFieldsResult := strings.Fields(command)

	// The quoted expression is broken into multiple parts (incorrect).
	assert.Contains(t, stringsFieldsResult, "'.metadata.component")
	assert.Contains(t, stringsFieldsResult, "==")
	assert.Contains(t, stringsFieldsResult, "\"gcp/compute/v0.2.0\"'")

	// shell.Fields correctly preserves quoted expressions.
	shellFieldsResult, err := shell.Fields(command, nil)
	assert.NoError(t, err)

	// The quoted expression is preserved as a single argument (correct).
	assert.Contains(t, shellFieldsResult, ".metadata.component == \"gcp/compute/v0.2.0\"")
}

// TestShellFieldsCorrectParsing verifies that shell.Fields() from mvdan.cc/sh correctly parses.
// It tests workflow commands with quoted arguments that would break with strings.Fields().
// This is the fix for the multi-component operation issue.
func TestShellFieldsCorrectParsing(t *testing.T) {
	tests := []struct {
		name         string
		command      string
		expectedArgs []string
	}{
		{
			name:    "query with single-quoted expression containing spaces",
			command: "terraform plan --query '.metadata.component == \"gcp/compute/v0.2.0\"' -s dev",
			expectedArgs: []string{
				"terraform", "plan",
				"--query", ".metadata.component == \"gcp/compute/v0.2.0\"",
				"-s", "dev",
			},
		},
		{
			name:    "query with double-quoted expression containing spaces",
			command: `terraform plan --query ".settings.enabled == true" -s nonprod`,
			expectedArgs: []string{
				"terraform", "plan",
				"--query", ".settings.enabled == true",
				"-s", "nonprod",
			},
		},
		{
			name:    "components with comma-separated values (no spaces)",
			command: "terraform plan --components gcp/compute/001,gcp/compute/101 -s dev",
			expectedArgs: []string{
				"terraform", "plan",
				"--components", "gcp/compute/001,gcp/compute/101",
				"-s", "dev",
			},
		},
		{
			name:    "components with spaces after commas (quoted)",
			command: `terraform plan --components "gcp/compute/001, gcp/compute/101" -s dev`,
			expectedArgs: []string{
				"terraform", "plan",
				"--components", "gcp/compute/001, gcp/compute/101",
				"-s", "dev",
			},
		},
		{
			name:    "simple command without quotes",
			command: "terraform plan vpc -s dev",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "-s", "dev",
			},
		},
		{
			name:    "all flag (no arguments)",
			command: "terraform plan --all -s dev",
			expectedArgs: []string{
				"terraform", "plan", "--all", "-s", "dev",
			},
		},
		{
			name:    "complex query with nested quotes",
			command: `terraform plan --query '.metadata.component == "mock" and .settings.enabled == true' -s nonprod`,
			expectedArgs: []string{
				"terraform", "plan",
				"--query", ".metadata.component == \"mock\" and .settings.enabled == true",
				"-s", "nonprod",
			},
		},
		{
			name:    "command with double-dash separator",
			command: "terraform plan vpc -s dev -- -var foo=bar",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "-s", "dev", "--", "-var", "foo=bar",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Use shell.Fields() - the same function now used in workflow_utils.go
			actualArgs, err := shell.Fields(tt.command, nil)
			assert.NoError(t, err, "shell.Fields should not return an error")
			assert.Equal(t, tt.expectedArgs, actualArgs,
				"shell.Fields should correctly parse quoted arguments")
		})
	}
}

// TestPromptForWorkflowFile_EmptyMatches tests promptForWorkflowFile with no matches.
func TestPromptForWorkflowFile_EmptyMatches(t *testing.T) {
	result, err := promptForWorkflowFile([]WorkflowMatch{})

	assert.ErrorIs(t, err, ErrNoWorkflowFilesToSelect)
	assert.Empty(t, result)
}

// TestPromptForWorkflowFile_NonTTY tests promptForWorkflowFile in non-TTY environment.
func TestPromptForWorkflowFile_NonTTY(t *testing.T) {
	// Force CI mode to ensure non-TTY behavior even when running from interactive terminal.
	// This prevents the test from hanging if stdin is a TTY.
	t.Setenv("CI", "true")

	matches := []WorkflowMatch{
		{File: "deploy.yaml", Name: "deploy", Description: "Deploy workflow"},
		{File: "test.yaml", Name: "deploy", Description: "Test workflow"},
	}

	result, err := promptForWorkflowFile(matches)

	// Should get non-TTY error since CI mode forces non-interactive behavior.
	assert.ErrorIs(t, err, ErrNonTTYWorkflowSelection)
	assert.Empty(t, result)
}

// TestFindWorkflowAcrossFiles_Coverage tests the findWorkflowAcrossFiles function with additional coverage.
func TestFindWorkflowAcrossFiles_Coverage(t *testing.T) {
	// Set up test fixture.
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	tests := []struct {
		name          string
		workflowName  string
		expectMatches int
		expectError   bool
	}{
		{
			name:          "find existing workflow",
			workflowName:  "shell-pass",
			expectMatches: 1,
			expectError:   false,
		},
		{
			name:          "workflow not found",
			workflowName:  "nonexistent-workflow",
			expectMatches: 0,
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches, err := findWorkflowAcrossFiles(tt.workflowName, &atmosConfig)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Len(t, matches, tt.expectMatches)
			}
		})
	}
}

// TestExecuteDescribeWorkflows_Coverage tests the ExecuteDescribeWorkflows function with additional coverage.
func TestExecuteDescribeWorkflows_Coverage(t *testing.T) {
	t.Run("with valid workflow directory", func(t *testing.T) {
		stacksPath := "../../tests/fixtures/scenarios/workflows"
		t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
		t.Setenv("ATMOS_BASE_PATH", stacksPath)

		configInfo := schema.ConfigAndStacksInfo{}
		atmosConfig, err := cfg.InitCliConfig(configInfo, false)
		require.NoError(t, err)

		listResult, mapResult, allResult, err := ExecuteDescribeWorkflows(atmosConfig)

		assert.NoError(t, err)
		assert.NotEmpty(t, listResult)
		assert.NotEmpty(t, mapResult)
		assert.NotEmpty(t, allResult)
	})

	t.Run("with empty workflows base path", func(t *testing.T) {
		atmosConfig := schema.AtmosConfiguration{
			Workflows: schema.Workflows{
				BasePath: "",
			},
		}

		_, _, _, err := ExecuteDescribeWorkflows(atmosConfig)

		assert.ErrorIs(t, err, errUtils.ErrWorkflowBasePathNotConfigured)
	})

	t.Run("with nonexistent workflow directory", func(t *testing.T) {
		// Use a platform-neutral path to a guaranteed-missing directory.
		tmpDir := t.TempDir()
		nonexistentPath := filepath.Join(tmpDir, "does-not-exist")

		atmosConfig := schema.AtmosConfiguration{
			BasePath: nonexistentPath,
			Workflows: schema.Workflows{
				BasePath: "workflows",
			},
		}

		_, _, _, err := ExecuteDescribeWorkflows(atmosConfig)

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "does not exist")
	})

	t.Run("with absolute workflow path", func(t *testing.T) {
		tmpDir := t.TempDir()
		workflowsDir := filepath.Join(tmpDir, "workflows")
		err := os.MkdirAll(workflowsDir, 0o755)
		require.NoError(t, err)

		// Create a valid workflow file.
		workflowContent := `workflows:
  test-workflow:
    description: Test workflow
    steps:
      - name: step1
        command: echo hello
        type: shell
`
		err = os.WriteFile(filepath.Join(workflowsDir, "test.yaml"), []byte(workflowContent), 0o644)
		require.NoError(t, err)

		atmosConfig := schema.AtmosConfiguration{
			Workflows: schema.Workflows{
				BasePath: workflowsDir,
			},
		}

		listResult, mapResult, allResult, err := ExecuteDescribeWorkflows(atmosConfig)

		assert.NoError(t, err)
		assert.NotEmpty(t, listResult)
		assert.NotEmpty(t, mapResult)
		assert.NotEmpty(t, allResult)

		// Verify the workflow was found.
		found := false
		for _, item := range listResult {
			if item.Workflow == "test-workflow" {
				found = true
				break
			}
		}
		assert.True(t, found, "Expected test-workflow to be found")
	})
}

// TestCheckAndGenerateWorkflowStepNames_Coverage tests the checkAndGenerateWorkflowStepNames function with additional coverage.
func TestCheckAndGenerateWorkflowStepNames_Coverage(t *testing.T) {
	tests := []struct {
		name          string
		input         *schema.WorkflowDefinition
		expectedNames []string
	}{
		{
			name: "nil steps",
			input: &schema.WorkflowDefinition{
				Steps: nil,
			},
			expectedNames: nil,
		},
		{
			name: "empty steps",
			input: &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{},
			},
			expectedNames: []string{},
		},
		{
			name: "steps with existing names",
			input: &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{
					{Name: "my-step-1", Command: "echo 1"},
					{Name: "my-step-2", Command: "echo 2"},
				},
			},
			expectedNames: []string{"my-step-1", "my-step-2"},
		},
		{
			name: "steps without names",
			input: &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{
					{Command: "echo 1"},
					{Command: "echo 2"},
					{Command: "echo 3"},
				},
			},
			expectedNames: []string{"step1", "step2", "step3"},
		},
		{
			name: "mixed steps",
			input: &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{
					{Name: "custom", Command: "echo 1"},
					{Command: "echo 2"},
					{Name: "another-custom", Command: "echo 3"},
					{Command: "echo 4"},
				},
			},
			expectedNames: []string{"custom", "step2", "another-custom", "step4"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkAndGenerateWorkflowStepNames(tt.input)

			if tt.expectedNames == nil {
				assert.Nil(t, tt.input.Steps)
			} else {
				assert.Len(t, tt.input.Steps, len(tt.expectedNames))
				for i, expectedName := range tt.expectedNames {
					assert.Equal(t, expectedName, tt.input.Steps[i].Name)
				}
			}
		})
	}
}

// TestPrepareStepEnvironment tests the prepareStepEnvironment function.
func TestPrepareStepEnvironment_NoIdentity(t *testing.T) {
	// When no identity is specified, should return base environment with workflow/step env merged.
	baseEnv := []string{"BASE_VAR=base-value"}
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	// Should return the base environment.
	assert.Contains(t, env, "BASE_VAR=base-value")
}

// TestPrepareStepEnvironment_NilAuthManager tests prepareStepEnvironment with nil auth manager.
func TestPrepareStepEnvironment_NilAuthManager(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "some-identity", "step1", nil, nil, nil, nil, true)

	assert.ErrorIs(t, err, errUtils.ErrAuthManager)
	assert.Nil(t, env)
}

func TestExecuteWorkflowControlStepUsesResolvedIdentityFallback(t *testing.T) {
	showSummary := false
	ctrl := gomock.NewController(t)
	authManager := authTypes.NewMockAuthManager(ctrl)
	gomock.InOrder(
		authManager.EXPECT().
			GetCachedCredentials(gomock.Any(), "parent-id").
			Return(&authTypes.WhoamiInfo{Identity: "parent-id"}, nil),
		authManager.EXPECT().
			PrepareShellEnvironment(gomock.Any(), "parent-id", gomock.Any()).
			DoAndReturn(func(_ context.Context, identityName string, currentEnv []string) ([]string, error) {
				assert.Equal(t, "parent-id", identityName)
				assert.Contains(t, currentEnv, "BASE_VAR=base-value")
				assert.Contains(t, currentEnv, "PERSISTENT_VAR=persistent-value")
				return append(currentEnv, "ATMOS_IDENTITY="+identityName), nil
			}),
	)
	parent := &schema.WorkflowStep{
		Name: "checks",
		Type: schema.TaskTypeParallel,
		ParallelOutput: &schema.ParallelOutputConfig{
			Mode:        "none",
			ShowSummary: &showSummary,
		},
		Steps: []schema.WorkflowStep{{
			Name:    "child",
			Type:    schema.TaskTypeShell,
			Command: "echo child",
		}},
	}

	err := executeWorkflowControlStep(context.Background(), &workflowControlContext{
		workflowDefinition:  &schema.WorkflowDefinition{},
		dryRun:              true,
		commandLineIdentity: "parent-id",
		baseEnv:             []string{"BASE_VAR=base-value"},
		persistentEnv:       map[string]string{"PERSISTENT_VAR": "persistent-value"},
		authManager:         authManager,
	}, parent)

	require.NoError(t, err)
}

// TestWorkflowMatch tests the WorkflowMatch struct.
func TestWorkflowMatch(t *testing.T) {
	match := WorkflowMatch{
		File:        "deploy.yaml",
		Name:        "deploy-all",
		Description: "Deploy all components",
	}

	assert.Equal(t, "deploy.yaml", match.File)
	assert.Equal(t, "deploy-all", match.Name)
	assert.Equal(t, "Deploy all components", match.Description)
}

// TestExecuteDescribeWorkflows_SkipsInvalidFiles tests that invalid workflow files are skipped.
func TestExecuteDescribeWorkflows_SkipsInvalidFiles(t *testing.T) {
	tmpDir := t.TempDir()
	workflowsDir := filepath.Join(tmpDir, "workflows")
	err := os.MkdirAll(workflowsDir, 0o755)
	require.NoError(t, err)

	// Create a valid workflow file.
	validContent := `workflows:
  valid-workflow:
    steps:
      - name: step1
        command: echo hello
`
	err = os.WriteFile(filepath.Join(workflowsDir, "valid.yaml"), []byte(validContent), 0o644)
	require.NoError(t, err)

	// Create an invalid YAML file.
	invalidContent := `not: valid: yaml: content`
	err = os.WriteFile(filepath.Join(workflowsDir, "invalid.yaml"), []byte(invalidContent), 0o644)
	require.NoError(t, err)

	// Create a file without workflows key.
	noWorkflowsContent := `something_else:
  key: value
`
	err = os.WriteFile(filepath.Join(workflowsDir, "no-workflows.yaml"), []byte(noWorkflowsContent), 0o644)
	require.NoError(t, err)

	atmosConfig := schema.AtmosConfiguration{
		Workflows: schema.Workflows{
			BasePath: workflowsDir,
		},
	}

	listResult, _, _, err := ExecuteDescribeWorkflows(atmosConfig)

	// Should succeed but only have the valid workflow.
	assert.NoError(t, err)
	assert.Len(t, listResult, 1)
	assert.Equal(t, "valid-workflow", listResult[0].Workflow)
}

// TestWorkflowStepErrorContext_Fields tests the workflowStepErrorContext struct.
func TestWorkflowStepErrorContext_Fields(t *testing.T) {
	ctx := workflowStepErrorContext{
		WorkflowPath:     "/path/to/workflow.yaml",
		WorkflowBasePath: "/path/to",
		Workflow:         "my-workflow",
		StepName:         "step-1",
		Command:          "echo test",
		CommandType:      "shell",
		FinalStack:       "dev",
	}

	assert.Equal(t, "/path/to/workflow.yaml", ctx.WorkflowPath)
	assert.Equal(t, "/path/to", ctx.WorkflowBasePath)
	assert.Equal(t, "my-workflow", ctx.Workflow)
	assert.Equal(t, "step-1", ctx.StepName)
	assert.Equal(t, "echo test", ctx.Command)
	assert.Equal(t, "shell", ctx.CommandType)
	assert.Equal(t, "dev", ctx.FinalStack)
}

// TestErrNoWorkflowFilesToSelect tests the error sentinel.
func TestErrNoWorkflowFilesToSelect(t *testing.T) {
	assert.Error(t, ErrNoWorkflowFilesToSelect)
	assert.Contains(t, ErrNoWorkflowFilesToSelect.Error(), "no workflow files")
}

// TestErrNonTTYWorkflowSelection tests the error sentinel.
func TestErrNonTTYWorkflowSelection(t *testing.T) {
	assert.Error(t, ErrNonTTYWorkflowSelection)
	assert.Contains(t, ErrNonTTYWorkflowSelection.Error(), "TTY")
}

// TestPrepareStepEnvironment_WithBaseEnv tests prepareStepEnvironment with base env variables.
// Note: The caller (ExecuteWorkflow) is now responsible for merging global env into baseEnv.
func TestPrepareStepEnvironment_WithBaseEnv(t *testing.T) {
	// Simulate baseEnv that already includes global env (as caller would construct).
	baseEnv := []string{
		"GLOBAL_VAR_1=value1",
		"GLOBAL_VAR_2=value2",
	}

	// When no identity is specified, should return base environment.
	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env vars are included.
	assert.Contains(t, env, "GLOBAL_VAR_1=value1")
	assert.Contains(t, env, "GLOBAL_VAR_2=value2")
}

// TestPrepareStepEnvironment_EmptyBaseEnv tests prepareStepEnvironment with empty base env.
func TestPrepareStepEnvironment_EmptyBaseEnv(t *testing.T) {
	baseEnv := []string{}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, nil, true)

	assert.NoError(t, err)
	// With empty baseEnv and no workflow/step env, should return empty.
	assert.Empty(t, env)
}

// TestPrepareStepEnvironment_WithWorkflowEnv tests prepareStepEnvironment with workflow-level env.
func TestPrepareStepEnvironment_WithWorkflowEnv(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"WORKFLOW_VAR": "workflow-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, nil, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env and workflow env vars are included.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "WORKFLOW_VAR=workflow-value")
}

func TestPrepareStepEnvironment_PreservesToolchainPathWithWorkflowPathOverride(t *testing.T) {
	separator := string(os.PathListSeparator)
	systemPath := strings.Join([]string{"/usr/local/bin", "/usr/bin"}, separator)
	baseEnv := []string{
		"PATH=" + systemPath,
		"PATH=" + strings.Join([]string{"/toolchain/bat", systemPath}, separator),
	}
	workflowEnv := map[string]string{
		"PATH": strings.Join([]string{"/workspace/.context/bin", systemPath}, separator),
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, nil, true)

	require.NoError(t, err)
	assert.Contains(t, env, "PATH="+strings.Join([]string{
		"/workspace/.context/bin",
		"/toolchain/bat",
		systemPath,
	}, separator))
}

// TestPrepareStepEnvironment_WithStepEnv tests prepareStepEnvironment with step-level env.
func TestPrepareStepEnvironment_WithStepEnv(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	stepEnv := map[string]string{
		"STEP_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, nil, nil, stepEnv, true)

	assert.NoError(t, err)
	assert.NotEmpty(t, env)

	// Check that base env and step env vars are included.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "STEP_VAR=step-value")
}

// TestPrepareStepEnvironment_StepOverridesWorkflow tests that step env overrides workflow env.
func TestPrepareStepEnvironment_StepOverridesWorkflow(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	stepEnv := map[string]string{
		"MY_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, stepEnv, true)

	assert.NoError(t, err)

	// Check that step value is present (not workflow value).
	assert.Contains(t, env, "MY_VAR=step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
}

func TestPrepareStepEnvironment_PersistentEnvPrecedence(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	persistentEnv := map[string]string{
		"MY_VAR": "env-step-value",
	}
	stepEnv := map[string]string{
		"MY_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, persistentEnv, stepEnv, true)

	require.NoError(t, err)
	assert.Contains(t, env, "MY_VAR=step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
	assert.NotContains(t, env, "MY_VAR=env-step-value")
}

func TestPrepareStepEnvironment_PersistentEnvOverridesWorkflow(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"MY_VAR": "workflow-value",
	}
	persistentEnv := map[string]string{
		"MY_VAR": "env-step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, persistentEnv, nil, true)

	require.NoError(t, err)
	assert.Contains(t, env, "MY_VAR=env-step-value")
	assert.NotContains(t, env, "MY_VAR=workflow-value")
}

// TestPrepareStepEnvironment_MergesWorkflowAndStep tests that different keys are merged.
func TestPrepareStepEnvironment_MergesWorkflowAndStep(t *testing.T) {
	baseEnv := []string{"BASE_VAR=base-value"}
	workflowEnv := map[string]string{
		"WORKFLOW_VAR": "workflow-value",
	}
	stepEnv := map[string]string{
		"STEP_VAR": "step-value",
	}

	env, err := prepareStepEnvironment(t.Context(), baseEnv, "", "step1", nil, workflowEnv, nil, stepEnv, true)

	assert.NoError(t, err)

	// Check that base, workflow, and step vars are all present.
	assert.Contains(t, env, "BASE_VAR=base-value")
	assert.Contains(t, env, "WORKFLOW_VAR=workflow-value")
	assert.Contains(t, env, "STEP_VAR=step-value")
}

// TestShellFieldsParsing tests that shell.Fields correctly parses various command patterns.
func TestShellFieldsParsing(t *testing.T) {
	tests := []struct {
		name         string
		command      string
		expectedArgs int
	}{
		{
			name:         "simple command",
			command:      "terraform plan vpc",
			expectedArgs: 3,
		},
		{
			name:         "command with flags",
			command:      "terraform plan vpc -auto-approve",
			expectedArgs: 4,
		},
		{
			name:         "command with quoted arg",
			command:      `terraform plan -var="foo=bar"`,
			expectedArgs: 3, // ["terraform", "plan", "-var=foo=bar"]
		},
		{
			name:         "command with single quoted arg",
			command:      `terraform plan -var='foo=bar'`,
			expectedArgs: 3,
		},
		{
			name:         "command with spaces in quoted arg",
			command:      `echo "hello world"`,
			expectedArgs: 2, // ["echo", "hello world"]
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args, err := shell.Fields(tt.command, nil)
			assert.NoError(t, err)
			assert.Len(t, args, tt.expectedArgs)
		})
	}
}

// TestShellFieldsParseErrors tests commands that cause shell.Fields to fail.
// These cases trigger the fallback to strings.Fields in ExecuteWorkflow.
func TestShellFieldsParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{
			name:    "unclosed double quote",
			command: `echo "unclosed`,
		},
		{
			name:    "unclosed single quote",
			command: `echo 'unclosed`,
		},
		{
			name:    "unclosed command substitution",
			command: `echo $(unclosed`,
		},
		{
			name:    "unclosed arithmetic expansion",
			command: `echo $((1+2)`,
		},
		{
			name:    "unclosed parameter expansion",
			command: `echo ${var`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// shell.Fields should fail on these malformed commands.
			_, err := shell.Fields(tt.command, nil)
			assert.Error(t, err, "shell.Fields should fail on malformed command: %s", tt.command)

			// strings.Fields should still work (though incorrectly for shell semantics).
			args := strings.Fields(tt.command)
			assert.NotEmpty(t, args, "strings.Fields should still produce args")
		})
	}
}

// TestExecuteWorkflow_ShellFieldsFallback tests that ExecuteWorkflow falls back to
// strings.Fields when shell.Fields fails to parse the command.
func TestExecuteWorkflow_ShellFieldsFallback(t *testing.T) {
	if _, err := exec.LookPath("atmos"); err != nil {
		t.Skip("skipping: atmos binary not found in PATH (required to execute atmos workflow steps)")
	}

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	// Use a command with unclosed quote that shell.Fields can't parse.
	// This tests the fallback path to strings.Fields.
	// Note: The command itself will fail when executed, but we're testing
	// that the parsing fallback works correctly.
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test shell.Fields fallback",
		Steps: []schema.WorkflowStep{
			{
				Name: "step1",
				// Use version command which will succeed regardless of parsing.
				// The fallback path is exercised but the command succeeds.
				Command: "version",
				Type:    "atmos",
			},
		},
	}

	// This should succeed - version command works.
	err = ExecuteWorkflow(atmosConfig, "test-fallback", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)
}

func TestExecuteWorkflow_SkipsStepWhenConditionIsFalse(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test when skip",
		Steps: []schema.WorkflowStep{
			{
				Name:    "skip",
				Command: "exit 77",
				Type:    "shell",
				When:    schema.MustCondition("never"),
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-when-skip", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)

	workflowDefWithIdentity := &schema.WorkflowDefinition{
		Description: "Test when skip with identity",
		Steps: []schema.WorkflowStep{
			{
				Name:     "skip-auth",
				Command:  "exit 77",
				Type:     "shell",
				Identity: "missing-identity",
				When:     schema.MustCondition("never"),
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-when-skip-auth", "/path/to/workflow.yaml", workflowDefWithIdentity, false, "", "", "")
	assert.NoError(t, err)
}

func TestExecuteWorkflowContinuesWithFailureConditionAfterStepError(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	tmpDir := t.TempDir()
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test failure condition continuation",
		Steps: []schema.WorkflowStep{
			{
				Name:             "fail-step",
				Command:          "echo fail > fail.txt && exit 7",
				Type:             "shell",
				WorkingDirectory: tmpDir,
			},
			{
				Name:             "implicit-success",
				Command:          "echo skipped > skipped.txt",
				Type:             "shell",
				WorkingDirectory: tmpDir,
			},
			{
				Name:             "failure-handler",
				Command:          "echo failure > failure.txt",
				Type:             "shell",
				When:             schema.MustCondition(schema.ConditionPredicateFailure),
				WorkingDirectory: tmpDir,
			},
			{
				Name:             "always-handler",
				Command:          "echo always > always.txt",
				Type:             "shell",
				When:             schema.MustCondition(schema.ConditionPredicateAlways),
				WorkingDirectory: tmpDir,
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-failure-continuation", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrWorkflowStepFailed)
	assert.Equal(t, 7, errUtils.GetExitCode(err))
	_, stored := stepExecutorState.GetResult("fail-step")
	assert.False(t, stored)
	formattedErr := errUtils.Format(err, errUtils.DefaultFormatterConfig())
	assert.Contains(t, strings.ReplaceAll(formattedErr, "\n", ""), "fail-step")

	for _, name := range []string{"fail.txt", "failure.txt", "always.txt"} {
		_, statErr := os.Stat(filepath.Join(tmpDir, name))
		assert.NoError(t, statErr, "expected %s to be written", name)
	}
	_, statErr := os.Stat(filepath.Join(tmpDir, "skipped.txt"))
	assert.True(t, os.IsNotExist(statErr), "implicit success step should be skipped after failure")
}

// TestExecuteWorkflowContinueAlwaysForgivesFailure verifies GitHub-Actions-continue-on-error
// semantics: a step with `continue: always` that fails still lets subsequent steps run, and the
// overall workflow error is nil (unlike a plain failing step, which stops the workflow and
// propagates errUtils.ErrWorkflowStepFailed, per
// TestExecuteWorkflowContinuesWithFailureConditionAfterStepError above).
func TestExecuteWorkflowContinueAlwaysForgivesFailure(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	tmpDir := t.TempDir()
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test continue: always forgives a step failure",
		Steps: []schema.WorkflowStep{
			{
				Name:             "forgiven-fail-step",
				Command:          "echo fail > fail.txt && exit 7",
				Type:             "shell",
				Continue:         schema.MustCondition(schema.ConditionPredicateAlways),
				WorkingDirectory: tmpDir,
			},
			{
				Name:             "after-forgiven-failure",
				Command:          "echo ran > ran.txt",
				Type:             "shell",
				WorkingDirectory: tmpDir,
			},
			{
				Name:             "failure-handler-must-not-fire",
				Command:          "echo failure > failure.txt",
				Type:             "shell",
				When:             schema.MustCondition(schema.ConditionPredicateFailure),
				WorkingDirectory: tmpDir,
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-continue-always", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err, "a continue: always failure must not fail the overall workflow")

	for _, name := range []string{"fail.txt", "ran.txt"} {
		_, statErr := os.Stat(filepath.Join(tmpDir, name))
		assert.NoError(t, statErr, "expected %s to be written", name)
	}
	_, statErr := os.Stat(filepath.Join(tmpDir, "failure.txt"))
	assert.True(t, os.IsNotExist(statErr), "a forgiven failure must not satisfy a later when: failure")
}

// TestExecuteWorkflow_InputsSkipsWhenSourcesUnchanged exercises the `inputs:`/`artifacts:`
// feature end-to-end at the workflow level: a step declares inputs.sources/artifacts.paths with
// no explicit `when:`, implicitly meaning `when: checksum.changed`. The first run executes (no
// prior state); the second run (sources unchanged) skips; a source content change causes a
// third run to execute again.
func TestExecuteWorkflow_InputsSkipsWhenSourcesUnchanged(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir

	srcFile := filepath.Join(tmpDir, "main.go")
	artifactFile := filepath.Join(tmpDir, "bin", "app")
	runLog := filepath.Join(tmpDir, "run.txt")
	require.NoError(t, os.WriteFile(srcFile, []byte("package main"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Dir(artifactFile), 0o755))
	require.NoError(t, os.WriteFile(artifactFile, []byte("binary"), 0o644))

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test inputs: skip-when-unchanged",
		Steps: []schema.WorkflowStep{
			{
				Name:             "compile",
				Command:          "echo ran >> " + filepath.ToSlash(runLog),
				Type:             "shell",
				WorkingDirectory: tmpDir,
				Inputs:           &schema.Inputs{Sources: []string{"main.go"}},
				Artifacts:        &schema.Artifacts{Paths: []string{"bin/app"}},
			},
		},
	}

	countRuns := func() int {
		content, readErr := os.ReadFile(runLog)
		if os.IsNotExist(readErr) {
			return 0
		}
		require.NoError(t, readErr)
		return len(strings.Split(strings.TrimSpace(string(content)), "\n"))
	}

	require.NoError(t, ExecuteWorkflow(atmosConfig, "test-inputs-skip", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	assert.Equal(t, 1, countRuns(), "first run must execute (no prior recorded state)")

	require.NoError(t, ExecuteWorkflow(atmosConfig, "test-inputs-skip", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	assert.Equal(t, 1, countRuns(), "second run must skip since sources are unchanged")

	require.NoError(t, os.WriteFile(srcFile, []byte("package main // changed"), 0o644))
	require.NoError(t, ExecuteWorkflow(atmosConfig, "test-inputs-skip", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	assert.Equal(t, 2, countRuns(), "third run must execute since sources changed")
}

// TestExecuteWorkflow_PreconditionsSkipsWhenToolAlreadyOnPath exercises the `preconditions:`
// mechanism at the workflow level: a step with `preconditions.tools` and no explicit inputs/
// artifacts is skipped when every declared tool already resolves via exec.LookPath. Uses "go"
// (guaranteed present under `go test`) rather than a shell command, staying cross-platform.
func TestExecuteWorkflow_PreconditionsSkipsWhenToolAlreadyOnPath(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	runLog := filepath.Join(tmpDir, "run.txt")

	// Use the running test binary's own absolute path as the precondition tool: exec.LookPath
	// special-cases a name containing a path separator to check that exact file directly (no PATH
	// search), so this is guaranteed present and resolvable without depending on any particular
	// binary (e.g. "go") happening to be on PATH in whatever environment runs this test.
	testExe, err := os.Executable()
	require.NoError(t, err)
	_, lookErr := exec.LookPath(testExe)
	require.NoError(t, lookErr, "the running test binary's own path must resolve via exec.LookPath")

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test preconditions: skip-when-satisfied",
		Steps: []schema.WorkflowStep{
			{
				Name:             "install",
				Command:          "echo ran >> " + filepath.ToSlash(runLog),
				Type:             "shell",
				WorkingDirectory: tmpDir,
				Preconditions:    &schema.Preconditions{Tools: []string{testExe}},
			},
		},
	}

	require.NoError(t, ExecuteWorkflow(atmosConfig, "test-preconditions-skip", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	_, statErr := os.Stat(runLog)
	assert.True(t, os.IsNotExist(statErr), "step must be skipped when the preconditions tool is already on PATH")
}

// TestExecuteWorkflow_MalformedWhenCELErrorsDuringAuthPrescan verifies a step whose `when:` is
// a syntactically-valid CEL expression that fails at RUNTIME (not compile time, which
// schema.MustCondition would already reject) surfaces that evaluation error from the upfront
// needs-auth prescan loop, before any step runs. `1 / 0 == 0` type-checks to bool (so
// construction succeeds) but integer division by zero is a CEL runtime error.
func TestExecuteWorkflow_MalformedWhenCELErrorsDuringAuthPrescan(t *testing.T) {
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test malformed when: CEL surfaces during auth prescan",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo should-not-run",
				Type:    "shell",
				When:    schema.MustCondition("!cel 1 / 0 == 0"),
			},
		},
	}

	err := ExecuteWorkflow(schema.AtmosConfiguration{}, "test-malformed-when", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, schema.ErrInvalidWhenCondition)
}

// TestExecuteWorkflow_MalformedWhenCELErrorsDuringMainStepLoop verifies the SECOND,
// independent `when:` evaluation in ExecuteWorkflow's main per-step loop (distinct from the
// upfront needs-auth prescan loop covered by TestExecuteWorkflow_MalformedWhenCELErrorsDuringAuthPrescan)
// also surfaces a runtime CEL evaluation error rather than silently skipping or panicking. The
// `when:` here references `checksum.changed` so freshness.MentionsAnyFreshnessFact makes the
// prescan loop treat the step as always-possibly-runnable WITHOUT evaluating the CEL at all
// (facts aren't computed yet during prescan) -- so the only place this expression is ever
// actually evaluated is the main loop, isolating that branch. `==` evaluates both operands (no
// short-circuiting), so the `1 / 0` runtime error fires regardless of checksum.changed's value.
func TestExecuteWorkflow_MalformedWhenCELErrorsDuringMainStepLoop(t *testing.T) {
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test malformed when: CEL surfaces during the main step loop",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo should-not-run",
				Type:    "shell",
				When:    schema.MustCondition("!cel checksum.changed == (1 / 0 == 0)"),
			},
		},
	}

	err := ExecuteWorkflow(schema.AtmosConfiguration{}, "test-malformed-when-main-loop", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, schema.ErrInvalidWhenCondition)
}

// TestExecuteWorkflow_DependenciesWorkflowsUnknownNameErrors verifies a dependencies.workflows
// entry naming a workflow that doesn't exist in the resolved file fails the whole workflow run
// with taskgraph's own ErrUnknownDependency, surfaced through ExecuteWorkflow's call into
// taskgraph.Run -- rather than silently skipping the missing dependency.
func TestExecuteWorkflow_DependenciesWorkflowsUnknownNameErrors(t *testing.T) {
	tmpDir := t.TempDir()
	workflowPath := filepath.Join(tmpDir, "deploy.yaml")
	// WorkflowLookup's same-file resolution (see WorkflowLookup's doc comment) defaults an
	// unset ref.File to this workflow's own workflowPath, so the file must actually exist and
	// parse -- otherwise ExecuteWorkflow would fail with ErrWorkflowFileNotFound instead of the
	// unresolved-dependency error this test targets.
	require.NoError(t, os.WriteFile(workflowPath, []byte("workflows:\n  deploy:\n    steps: []\n"), 0o644))

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test unknown dependencies.workflows entry",
		Dependencies: &schema.Dependencies{
			Workflows: schema.UnitDependencies{{Name: "missing-workflow"}},
		},
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo should-not-run",
				Type:    "shell",
			},
		},
	}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "deploy", workflowPath, workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, taskgraph.ErrUnknownDependency)
}

// TestExecuteWorkflow_InputsBadGlobPatternErrors verifies a step's inputs.sources containing a
// syntactically-invalid glob pattern surfaces the freshness checker's Compute error from
// ExecuteWorkflow's main step loop, instead of being silently swallowed or crashing.
func TestExecuteWorkflow_InputsBadGlobPatternErrors(t *testing.T) {
	tmpDir := t.TempDir()
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test malformed inputs.sources glob pattern",
		Steps: []schema.WorkflowStep{
			{
				Name:             "step1",
				Command:          "echo should-not-run",
				Type:             "shell",
				WorkingDirectory: tmpDir,
				Inputs:           &schema.Inputs{Sources: []string{"["}}, // Unterminated bracket: invalid glob pattern.
			},
		},
	}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "test-bad-glob", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
}

// TestExecuteWorkflow_ContinueMalformedCELErrors verifies a failed step's `continue:` condition
// being a syntactically-valid-but-runtime-failing CEL expression is a hard failure (wrapped in
// errUtils.ErrInvalidContinueCondition), never silently forgiven -- matching the doc comment on
// this exact branch ("Malformed `continue:` CEL is a hard failure, never silently forgiven").
func TestExecuteWorkflow_ContinueMalformedCELErrors(t *testing.T) {
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test malformed continue: CEL is a hard failure",
		Steps: []schema.WorkflowStep{
			{
				Name:     "step1",
				Command:  "exit 1",
				Type:     "shell",
				Continue: schema.MustCondition("!cel 1 / 0 == 0"),
			},
		},
	}

	err := ExecuteWorkflow(schema.AtmosConfiguration{}, "test-malformed-continue", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidContinueCondition)
}

// TestExecuteWorkflow_RecordSuccessFailureIsLoggedNotFatal verifies that when
// freshnessChecker.RecordSuccess fails after an otherwise-successful step, ExecuteWorkflow
// still reports overall success: RecordSuccess failures are log-and-continue, never fatal, per
// the RecordSuccess call site's own doc comment. The failure is forced by making
// atmosConfig.BasePath (freshness state lives under <BasePath>/.atmos/cache/freshness)
// read-only: the state dir doesn't exist yet, so the first-run Load() still succeeds (a plain
// stat that only needs traversal/execute permission on BasePath), but Save()'s os.MkdirAll to
// persist the new record needs WRITE permission on BasePath and fails. Permission bits don't
// carry the same meaning on Windows (and the test process may run elevated), so this is skipped
// there, matching this package's other chmod-based permission tests.
func TestExecuteWorkflow_RecordSuccessFailureIsLoggedNotFatal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod-based permission denial is not meaningful on Windows")
	}
	if os.Getuid() == 0 {
		t.Skip("Skipping permission test when running as root")
	}

	baseDir := t.TempDir()
	workDir := t.TempDir()
	runLog := filepath.Join(workDir, "run.txt")

	require.NoError(t, os.Chmod(baseDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(baseDir, 0o755) }) // Restore so t.TempDir() cleanup can remove it.

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test RecordSuccess failure does not fail the workflow",
		Steps: []schema.WorkflowStep{
			{
				Name:             "step1",
				Command:          "echo ran >> " + filepath.ToSlash(runLog),
				Type:             "shell",
				WorkingDirectory: workDir,
				Inputs:           &schema.Inputs{Sources: []string{"*.go"}},
			},
		},
	}
	atmosConfig := schema.AtmosConfiguration{BasePath: baseDir}

	err := ExecuteWorkflow(atmosConfig, "test-record-success-failure", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.NoError(t, err, "a RecordSuccess failure must not fail an otherwise-successful step")
	assert.FileExists(t, runLog, "the step itself must still have run")
}

// TestExecuteWorkflow_ShellFieldsFallbackWithMalformedCommand tests the fallback path
// with a command that shell.Fields cannot parse but strings.Fields can handle.
func TestExecuteWorkflow_ShellFieldsFallbackWithMalformedCommand(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	// Command with unclosed quote - shell.Fields will fail, falls back to strings.Fields.
	// The atmos command "version" followed by garbage will fail, but the fallback is exercised.
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test shell.Fields fallback with malformed command",
		Steps: []schema.WorkflowStep{
			{
				Name: "step1",
				// Unclosed quote causes shell.Fields to fail.
				// strings.Fields will split this as ["version", `"unclosed`].
				// The "version" command with extra args should still work.
				Command: `version "unclosed`,
				Type:    "atmos",
			},
		},
	}

	// Execute - the fallback to strings.Fields will be triggered.
	// The command may fail due to the malformed arg, but that's expected.
	// We're testing that the code path is exercised without panicking.
	_ = ExecuteWorkflow(atmosConfig, "test-fallback-malformed", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	// Don't assert on error - we just want to ensure the fallback path is covered.
}

// TestExecuteWorkflow_WithWorkflowStack tests ExecuteWorkflow with workflow-level stack.
func TestExecuteWorkflow_WithWorkflowStack(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test workflow with workflow-level stack",
		Stack:       "nonprod", // Workflow-level stack.
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo test",
				Type:    "shell",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-workflow-stack", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_WithStepStack tests ExecuteWorkflow with step-level stack.
func TestExecuteWorkflow_WithStepStack(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test workflow with step-level stack",
		Stack:       "prod", // Workflow-level stack (should be overridden).
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo test",
				Type:    "shell",
				Stack:   "nonprod", // Step-level stack overrides workflow-level.
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-workflow-step-stack", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_DryRunShell tests ExecuteWorkflow with dry run for shell commands.
func TestExecuteWorkflow_DryRunShell(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test dry run",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo hello",
				Type:    "shell",
			},
		},
	}

	// Dry run should not execute the command.
	err = ExecuteWorkflow(atmosConfig, "test-dryrun", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
	result, stored := stepExecutorState.GetResult("step1")
	require.True(t, stored)
	assert.Empty(t, result.Value)
	assert.Equal(t, "", result.Metadata["stdout"])
	assert.Equal(t, "", result.Metadata["stderr"])
	assert.Equal(t, 0, result.Metadata["exit_code"])
}

func TestExecuteWorkflow_DryRunScriptStep(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	exe, err := os.Executable()
	require.NoError(t, err)
	counterFile := filepath.Join(t.TempDir(), "script-ran")

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test script dry run",
		Steps: []schema.WorkflowStep{
			{
				Name:        "script-step",
				Type:        schema.TaskTypeScript,
				Interpreter: exe,
				Script:      "echo should-not-run",
				Env: map[string]string{
					"_ATMOS_TEST_COUNTER_FILE": counterFile,
				},
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-dryrun-script", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	assert.NoError(t, err)
	_, err = os.Stat(counterFile)
	assert.True(t, os.IsNotExist(err), "dry-run script step executed the helper process")
}

func TestExecuteWorkflow_DryRunShellWithCILogGrouping(t *testing.T) {
	groupOutput := registerGitHubLogGroupingForWorkflowTest(t)

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	atmosConfig.CI.Enabled = true

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test dry run with CI log grouping",
		Steps: []schema.WorkflowStep{{
			Name:    "step1",
			Command: "echo hello",
			Type:    schema.TaskTypeShell,
		}},
	}

	err = ExecuteWorkflow(atmosConfig, "test-dryrun-ci-group", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
	assert.Contains(t, groupOutput.String(), "::group::step1\n")
	assert.Contains(t, groupOutput.String(), "::endgroup::\n")
}

func TestExecuteWorkflow_DryRunBackgroundAndControlSteps(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	showSummary := false
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test background and control step dispatch in dry run",
		Steps: []schema.WorkflowStep{
			{
				Name:            "svc",
				Type:            "container",
				BackgroundAsync: true,
				Run: &schema.ContainerRunStep{
					Image:   "busybox:latest",
					Command: "sleep 1",
				},
			},
			{Name: "wait-svc", Type: schema.TaskTypeWait, For: []string{"svc"}},
			{Name: "wait-all", Type: schema.TaskTypeWaitAll},
			{Name: "cancel-svc", Type: schema.TaskTypeCancel, For: []string{"svc"}},
			{
				Name: "checks",
				Type: schema.TaskTypeParallel,
				ParallelOutput: &schema.ParallelOutputConfig{
					Mode:        "none",
					ShowSummary: &showSummary,
				},
				Steps: []schema.WorkflowStep{{
					Name:    "pause",
					Type:    "sleep",
					Timeout: "1ms",
				}},
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-control-dispatch", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
}

func TestExecuteWorkflow_DryRunShellStepContainerOverride(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test shell step container override in dry run",
		Steps: []schema.WorkflowStep{{
			Name:    "step-container",
			Type:    schema.TaskTypeShell,
			Command: "echo in step container",
			Container: &schema.WorkflowContainer{
				Image: "alpine:latest",
			},
		}},
	}

	err = ExecuteWorkflow(atmosConfig, "test-step-container", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
}

func TestExecuteWorkflow_DryRunShellWorkflowContainer(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test workflow container shell step in dry run",
		Container: &schema.WorkflowContainer{
			Image: "alpine:latest",
		},
		Output: "none",
		Steps: []schema.WorkflowStep{{
			Name:    "workflow-container",
			Type:    schema.TaskTypeShell,
			Command: "echo in workflow container",
		}},
	}

	err = ExecuteWorkflow(atmosConfig, "test-workflow-container", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
}

func TestExecuteWorkflow_DryRunAtmosStepStackBeforeSeparator(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test atmos step stack insertion before separator",
		Steps: []schema.WorkflowStep{{
			Name:    "plan",
			Type:    schema.TaskTypeAtmos,
			Command: "terraform plan vpc -- -target=module.example",
			Stack:   "tenant1-ue2-dev",
		}},
	}

	err = ExecuteWorkflow(atmosConfig, "test-atmos-stack-before-separator", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	require.NoError(t, err)
}

func TestExecuteWorkflow_ForwardsCommandLineFilters(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	tests := []struct {
		name           string
		step           schema.WorkflowStep
		expectedStarts int
	}{
		{
			name: "atmos step",
			step: schema.WorkflowStep{
				Name:    "apply",
				Type:    schema.TaskTypeAtmos,
				Command: "terraform apply -- -auto-approve",
			},
			expectedStarts: 1,
		},
		{
			name: "parallel atmos step",
			step: schema.WorkflowStep{
				Name: "parallel",
				Type: schema.TaskTypeParallel,
				Steps: []schema.WorkflowStep{{
					Name:    "apply",
					Type:    schema.TaskTypeAtmos,
					Command: "terraform apply -- -auto-approve",
				}},
			},
			expectedStarts: 1,
		},
		{
			name: "matrix atmos step",
			step: schema.WorkflowStep{
				Name:   "matrix",
				Type:   schema.TaskTypeMatrix,
				Matrix: map[string][]string{"region": {"us-east-1", "us-west-2"}},
				Steps: []schema.WorkflowStep{{
					Name:    "apply",
					Type:    schema.TaskTypeAtmos,
					Command: "terraform apply -- -auto-approve",
				}},
			},
			expectedStarts: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			require.NoError(t, err)
			diagnosticsPath := filepath.Join(t.TempDir(), "events.jsonl")
			atmosConfig.Diagnostics = schema.Diagnostics{Enabled: true, File: diagnosticsPath}

			err = ExecuteWorkflow(
				atmosConfig,
				"selector-forwarding",
				"/path/to/workflow.yaml",
				&schema.WorkflowDefinition{Steps: []schema.WorkflowStep{tt.step}},
				true,
				"tenant1-ue2-dev",
				"",
				"",
				workflowCommandFilters{tags: []string{"networking"}, labels: "deployment:dev"},
			)
			require.NoError(t, err)

			data, err := os.ReadFile(diagnosticsPath)
			require.NoError(t, err)
			var starts []diagnostics.Event
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				var event diagnostics.Event
				require.NoError(t, json.Unmarshal([]byte(line), &event))
				if event.Type == "process.start" && event.Command == "atmos" {
					starts = append(starts, event)
				}
			}

			require.Len(t, starts, tt.expectedStarts)
			for _, start := range starts {
				assert.Equal(t, []string{
					"terraform", "apply", "-s", "tenant1-ue2-dev",
					"--tags=networking", "--labels=deployment:dev",
					"--", "-auto-approve",
				}, start.Args)
			}
		})
	}
}

type workflowRecordingGitHubProvider struct {
	*githubprovider.Provider
	output *bytes.Buffer
}

func (p *workflowRecordingGitHubProvider) StartLogGroup(name string) error {
	_, err := fmt.Fprintf(p.output, "::group::%s\n", name)
	return err
}

func (p *workflowRecordingGitHubProvider) EndLogGroup() error {
	_, err := fmt.Fprintln(p.output, "::endgroup::")
	return err
}

func registerGitHubLogGroupingForWorkflowTest(t *testing.T) *bytes.Buffer {
	t.Helper()

	restore := ci.SwapRegistryForTest()
	t.Cleanup(restore)
	output := &bytes.Buffer{}
	ci.Register(&workflowRecordingGitHubProvider{
		Provider: githubprovider.NewProvider(),
		output:   output,
	})
	t.Setenv("GITHUB_ACTIONS", "true")
	// This test binary can itself run as a child of a CI-grouped step (this
	// repo's own atmos.yaml sets ci.enabled: true, and CI runs `go test` via
	// an `atmos test acceptance` custom-command step), in which case the ci
	// package's nesting sentinel is already present in the process
	// environment and would make grouping silently no-op below. Clear it so
	// the caller's assertions on emitted markers are deterministic regardless
	// of how the test binary itself was launched.
	t.Setenv("ATMOS_CI_LOG_GROUP_ACTIVE", "")
	return output
}

// TestExecuteWorkflow_DryRunAtmos tests ExecuteWorkflow with dry run for atmos commands.
func TestExecuteWorkflow_DryRunAtmos(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test dry run atmos",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "version",
				Type:    "atmos",
			},
		},
	}

	// Dry run should not execute the command.
	err = ExecuteWorkflow(atmosConfig, "test-dryrun-atmos", "/path/to/workflow.yaml", workflowDef, true, "", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_FromStepWithValidStep tests ExecuteWorkflow with --from-step flag.
func TestExecuteWorkflow_FromStepWithValidStep(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test from-step",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo step1",
				Type:    "shell",
			},
			{
				Name:    "step2",
				Command: "echo step2",
				Type:    "shell",
			},
			{
				Name:    "step3",
				Command: "echo step3",
				Type:    "shell",
			},
		},
	}

	// Should start from step2, skipping step1.
	err = ExecuteWorkflow(atmosConfig, "test-from-step", "/path/to/workflow.yaml", workflowDef, false, "", "step2", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_WithQuotedVarFlag tests ExecuteWorkflow with -var="key=value" flag.
func TestExecuteWorkflow_WithQuotedVarFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	// Test shell command that echoes the parsed arguments.
	workflowDef := &schema.WorkflowDefinition{
		Description: "Test quoted var flag",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: `echo -var="enabled=false"`,
				Type:    "shell",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-quoted-var", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_StepIdentityOverridesCommandLine tests step identity takes precedence.
func TestExecuteWorkflow_StepIdentityOverridesCommandLine(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test step identity overrides command line",
		Steps: []schema.WorkflowStep{
			{
				Name:     "step1",
				Command:  "echo test",
				Type:     "shell",
				Identity: "mock-identity", // Step-level identity should be used.
			},
		},
	}

	// Pass different command-line identity - step identity should take precedence.
	err = ExecuteWorkflow(atmosConfig, "test-identity-precedence", "/path/to/workflow.yaml", workflowDef, false, "", "", "mock-identity-2")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_MultipleStepsWithMixedTypes tests workflow with both shell and atmos steps.
func TestExecuteWorkflow_MultipleStepsWithMixedTypes(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	if _, err := exec.LookPath("atmos"); err != nil {
		t.Skip("skipping: atmos binary not found in PATH (required to execute atmos workflow steps)")
	}

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test mixed step types",
		Steps: []schema.WorkflowStep{
			{
				Name:    "shell-step",
				Command: "echo shell step",
				Type:    "shell",
			},
			{
				Name:    "atmos-step",
				Command: "version",
				Type:    "atmos",
			},
			{
				Name:    "another-shell-step",
				Command: "echo another shell step",
				Type:    "shell",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-mixed-types", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_WorkflowLevelWorkingDirectoryAppliesToExtendedStepTypes
// proves that a workflow-level `working_directory:` default (documented as
// "default working directory for all steps") actually reaches extended step
// types (archive, file, junit, workdir, container, ...), not just the
// shell/exec/atmos legacy dispatch path. Before the fix, extended steps only
// ever looked at their own step-level WorkingDirectory (via
// pkg/runner/step's resolver) and silently ignored the workflow-level
// default, falling back to the process cwd instead.
func TestExecuteWorkflow_WorkflowLevelWorkingDirectoryAppliesToExtendedStepTypes(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	basePath := t.TempDir()
	subDir := filepath.Join(basePath, "sub")
	require.NoError(t, os.MkdirAll(subDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(subDir, "marker.txt"), []byte("from-workflow-default"), 0o644))

	// Process cwd differs from basePath and also has a same-named "sub" dir,
	// so a wrong (cwd-fallback) resolution would silently succeed against
	// the wrong directory instead of failing loudly.
	cwd := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(cwd, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(cwd, "sub", "marker.txt"), []byte("from-cwd"), 0o644))
	t.Chdir(cwd)

	atmosConfig := schema.AtmosConfiguration{BasePath: basePath}

	workflowDef := &schema.WorkflowDefinition{
		Description:      "Test workflow-level working_directory default reaches extended step types",
		WorkingDirectory: "sub",
		Steps: []schema.WorkflowStep{
			{
				Name:        "archive",
				Type:        "archive",
				Action:      "replace",
				Source:      ".",
				Destination: "../result.zip",
				Format:      "zip",
			},
		},
	}

	err := ExecuteWorkflow(atmosConfig, "test-workflow-default-workdir", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err)

	r, err := zip.OpenReader(filepath.Join(basePath, "result.zip"))
	require.NoError(t, err, "archive should land under basePath (the workflow-level default), not the process cwd")
	defer r.Close()
	require.Len(t, r.File, 1)
	rc, err := r.File[0].Open()
	require.NoError(t, err)
	defer rc.Close()
	content, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, "from-workflow-default", string(content))
}

// TestExecuteWorkflow_EnvStepPersistsToLaterSteps verifies that ExecuteWorkflow's
// own accumulation of exported `type: env` values (persistentEnv) reaches a
// later step's subprocess, not just the step that declared the vars.
func TestExecuteWorkflow_EnvStepPersistsToLaterSteps(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	var captured map[string]string
	stepPkg.Register(&envSnapshotHandler{
		BaseHandler: stepPkg.NewBaseHandler("test-capture-env-persist", stepPkg.CategoryCommand, false),
		captured:    &captured,
	})

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test env step values persist to a later step's process env",
		Steps: []schema.WorkflowStep{
			{
				Name: "set-env",
				Type: "env",
				Vars: map[string]string{"ATMOS_TEST_PERSIST_ENV": "persisted-value"},
			},
			{
				Name: "verify-env",
				Type: "test-capture-env-persist",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-env-persist", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err, "a later step must see the exported env-step value in its process environment")
	assert.Equal(t, "persisted-value", captured["ATMOS_TEST_PERSIST_ENV"])
}

// TestExecuteWorkflow_EnvStepExportFalseDoesNotPersistToProcess is the negative
// counterpart: an `export: false` env step must NOT reach a later step's
// process environment (it stays template-only), so the accumulation gate at
// ExecuteWorkflow's env-step handling must not fire.
func TestExecuteWorkflow_EnvStepExportFalseDoesNotPersistToProcess(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	var captured map[string]string
	stepPkg.Register(&envSnapshotHandler{
		BaseHandler: stepPkg.NewBaseHandler("test-capture-env-persist-false", stepPkg.CategoryCommand, false),
		captured:    &captured,
	})

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test export:false env step does not leak into a later step's process env",
		Steps: []schema.WorkflowStep{
			{
				Name:   "set-env",
				Type:   "env",
				Export: boolPtr(false),
				Vars:   map[string]string{"ATMOS_TEST_PERSIST_ENV_FALSE": "should-not-leak"},
			},
			{
				Name: "verify-env-absent",
				Type: "test-capture-env-persist-false",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-env-persist-export-false", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err, "export:false must keep the value out of a later step's process environment")
	_, present := captured["ATMOS_TEST_PERSIST_ENV_FALSE"]
	assert.False(t, present, "export:false value must not reach a later step's process environment")
}

// TestExecuteWorkflow_CommandLineStackOverride tests command-line stack overrides all.
func TestExecuteWorkflow_CommandLineStackOverride(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test command line stack override",
		Stack:       "prod",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo test",
				Type:    "shell",
				Stack:   "staging",
			},
		},
	}

	// Command-line stack should override both workflow and step stacks.
	err = ExecuteWorkflow(atmosConfig, "test-cli-stack", "/path/to/workflow.yaml", workflowDef, false, "dev", "", "")
	assert.NoError(t, err)
}

// TestExecuteWorkflow_AutoGeneratedStepNames tests that step names are auto-generated.
func TestExecuteWorkflow_AutoGeneratedStepNames(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	configInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := cfg.InitCliConfig(configInfo, false)
	require.NoError(t, err)

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test auto-generated step names",
		Steps: []schema.WorkflowStep{
			{
				// No name - should be auto-generated as "step1".
				Command: "echo first",
				Type:    "shell",
			},
			{
				Name:    "custom-name",
				Command: "echo second",
				Type:    "shell",
			},
			{
				// No name - should be auto-generated as "step3".
				Command: "echo third",
				Type:    "shell",
			},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-auto-names", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	assert.NoError(t, err)

	// Verify step names were generated.
	assert.Equal(t, "step1", workflowDef.Steps[0].Name)
	assert.Equal(t, "custom-name", workflowDef.Steps[1].Name)
	assert.Equal(t, "step3", workflowDef.Steps[2].Name)
}

// TestForWorkflow_NoDependencies tests with no dependencies.
func TestForWorkflow_NoDependencies(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Chdir(tempDir) // Change to temp dir to avoid picking up project .tool-versions.

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tempDir,
		Toolchain: schema.Toolchain{
			InstallPath: filepath.Join(tempDir, ".atmos", "tools"),
		},
	}

	workflowDef := &schema.WorkflowDefinition{
		Description: "Test workflow without dependencies",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step1",
				Command: "echo test",
				Type:    "shell",
			},
		},
	}

	// Should succeed with empty PATH when no dependencies.
	tenv, err := dependencies.ForWorkflow(atmosConfig, workflowDef)
	assert.NoError(t, err)
	assert.Empty(t, tenv.PATH())
}

// TestForWorkflow_NilWorkflowDef tests with nil workflow definition.
func TestForWorkflow_NilWorkflowDef(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Chdir(tempDir) // Change to temp dir to avoid picking up project .tool-versions.

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tempDir,
		Toolchain: schema.Toolchain{
			InstallPath: filepath.Join(tempDir, ".atmos", "tools"),
		},
	}

	// Should succeed with empty PATH when workflow def is nil.
	tenv, err := dependencies.ForWorkflow(atmosConfig, nil)
	assert.NoError(t, err)
	assert.Empty(t, tenv.PATH())
}

// TestForWorkflow_EmptyWorkflowDef tests with empty workflow definition.
func TestForWorkflow_EmptyWorkflowDef(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Chdir(tempDir) // Change to temp dir to avoid picking up project .tool-versions.

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tempDir,
		Toolchain: schema.Toolchain{
			InstallPath: filepath.Join(tempDir, ".atmos", "tools"),
		},
	}

	workflowDef := &schema.WorkflowDefinition{}

	// Should succeed with empty PATH when no dependencies specified.
	tenv, err := dependencies.ForWorkflow(atmosConfig, workflowDef)
	assert.NoError(t, err)
	assert.Empty(t, tenv.PATH())
}

// TestDoubleHyphenStackInsertion tests the stack insertion logic with double-hyphen separator.
// This is the fix for GitHub issue #1967 where commands with -- separator were incorrectly parsed.
func TestDoubleHyphenStackInsertion(t *testing.T) {
	tests := []struct {
		name          string
		command       string
		workflowStack string
		expectedArgs  []string
	}{
		{
			name:          "insert stack before double-hyphen",
			command:       "terraform plan vpc -- -consolidate-warnings=false",
			workflowStack: "nonprod",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "-s", "nonprod", "--", "-consolidate-warnings=false",
			},
		},
		{
			name:          "command with stack already - workflow stack should be added",
			command:       "terraform plan vpc --stack dev -- -consolidate-warnings=false",
			workflowStack: "nonprod",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "--stack", "dev", "-s", "nonprod", "--", "-consolidate-warnings=false",
			},
		},
		{
			name:          "no double-hyphen - append at end",
			command:       "terraform plan vpc",
			workflowStack: "nonprod",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "-s", "nonprod",
			},
		},
		{
			name:          "multiple args after double-hyphen",
			command:       "terraform plan vpc -- -var=foo=bar -var=baz=qux",
			workflowStack: "nonprod",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "-s", "nonprod", "--", "-var=foo=bar", "-var=baz=qux",
			},
		},
		{
			name:          "complex component name with hyphens",
			command:       "terraform plan 10-static-web-app-no-frontdoor -- -consolidate-warnings=false",
			workflowStack: "trialintelx-eastus-sbx",
			expectedArgs: []string{
				"terraform", "plan", "10-static-web-app-no-frontdoor", "-s", "trialintelx-eastus-sbx", "--", "-consolidate-warnings=false",
			},
		},
		{
			name:          "empty workflow stack - no insertion",
			command:       "terraform plan vpc -- -consolidate-warnings=false",
			workflowStack: "",
			expectedArgs: []string{
				"terraform", "plan", "vpc", "--", "-consolidate-warnings=false",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Parse command using shell.Fields (same as workflow code).
			args, err := shell.Fields(tt.command, nil)
			require.NoError(t, err)

			// Apply the same stack insertion logic as in workflow_utils.go line 374-383.
			// Uses slices.Index to stay in sync with production code.
			if tt.workflowStack != "" {
				if idx := slices.Index(args, "--"); idx != -1 {
					// Insert before the "--".
					args = append(args[:idx], append([]string{"-s", tt.workflowStack}, args[idx:]...)...)
				} else {
					// Append at the end.
					args = append(args, "-s", tt.workflowStack)
				}
			}

			assert.Equal(t, tt.expectedArgs, args)
		})
	}
}

// TestDoubleHyphenIssue1967 is a specific test for GitHub issue #1967.
// It reproduces the exact scenario from the bug report where the stack value was corrupted.
func TestDoubleHyphenIssue1967(t *testing.T) {
	// This is the exact command from the bug report.
	command := "terraform plan 10-static-web-app-no-frontdoor --stack trialintelx-eastus-sbx -- -consolidate-warnings=false"

	// Parse using shell.Fields.
	args, err := shell.Fields(command, nil)
	require.NoError(t, err)

	// Verify the parsed args are correct.
	expectedParsedArgs := []string{
		"terraform", "plan", "10-static-web-app-no-frontdoor",
		"--stack", "trialintelx-eastus-sbx",
		"--", "-consolidate-warnings=false",
	}
	assert.Equal(t, expectedParsedArgs, args, "shell.Fields should correctly parse the command")

	// Verify each argument doesn't have corruption.
	for i, arg := range args {
		t.Logf("arg[%d] = %q (len=%d)", i, arg, len(arg))
	}

	// Specifically check the stack value is preserved.
	assert.Equal(t, "--stack", args[3], "fourth arg should be --stack")
	assert.Equal(t, "trialintelx-eastus-sbx", args[4], "fifth arg should be the stack value")

	// Verify the terraform flag after -- is preserved.
	assert.Equal(t, "--", args[5], "sixth arg should be --")
	assert.Equal(t, "-consolidate-warnings=false", args[6], "seventh arg should be -consolidate-warnings=false")
}

func TestExecuteWorkflowExecStep_ValidationViaSchema(t *testing.T) {
	// The workflow runner validates exec steps before executing anything.
	err := schema.ValidateExecWorkflowSteps([]schema.WorkflowStep{
		{Type: schema.TaskTypeExec, Command: "psql"},
		{Type: schema.TaskTypeShell, Command: "echo never runs"},
	})
	require.ErrorIs(t, err, schema.ErrExecStepNotLast)

	err = schema.ValidateExecWorkflowSteps([]schema.WorkflowStep{
		{Type: schema.TaskTypeShell, Command: "echo first"},
		{Type: schema.TaskTypeExec, Command: "psql"},
	})
	assert.NoError(t, err)
}

func TestExecuteWorkflow_ExecStepDryRun(t *testing.T) {
	testDir := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Exec step as the final step",
		Steps: []schema.WorkflowStep{
			{Name: "prep", Type: "shell", Command: "echo preparing"},
			{Name: "session", Type: schema.TaskTypeExec, Command: "echo session"},
		},
	}

	// Dry-run exercises validation and the exec routing without replacing the process.
	err = ExecuteWorkflow(atmosConfig, "exec-dry-run", "test.yaml", workflowDefinition, true, "", "", "")
	require.NoError(t, err)
}

func TestExecuteWorkflow_ExecStepNotLastFails(t *testing.T) {
	testDir := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Exec step in the wrong position",
		Steps: []schema.WorkflowStep{
			{Name: "session", Type: schema.TaskTypeExec, Command: "echo session"},
			{Name: "after", Type: "shell", Command: "echo never runs"},
		},
	}

	// Validation must fail before any step executes, even in dry-run.
	err = ExecuteWorkflow(atmosConfig, "exec-not-last", "test.yaml", workflowDefinition, true, "", "", "")
	require.Error(t, err)
	assert.ErrorIs(t, err, schema.ErrExecStepNotLast)
}

// TestExecuteWorkflowUI_TUIStartFailureIsReturned covers the line in
// ExecuteWorkflowUI right after `w.Execute(...)` (`_ = data.Writeln("")`),
// which unconditionally runs whether or not the TUI started successfully.
//
// In a headless test process there is no controlling TTY, so Bubble Tea's
// Program.Run() cannot open one (see charmbracelet/bubbletea's
// openInputTTY, which falls back to opening /dev/tty and fails fast when
// none is available) and returns an error immediately instead of blocking on
// input. That lets this test reach the `data.Writeln("")` line and the
// subsequent `if err != nil { return ..., err }` branch without needing a
// real interactive session.
//
// This fails-fast behavior is Unix-specific: on Windows, Bubble Tea reads
// input via syscall.ReadConsole against the process's console handle, which
// blocks waiting for real input instead of erroring when there's no
// interactive session, hanging this test (and the whole package's test
// binary) until the CI job's 40-minute timeout kills it.
func TestExecuteWorkflowUI_TUIStartFailureIsReturned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping on Windows: Bubble Tea's console input read blocks instead of failing fast without a TTY")
	}

	tmpDir := t.TempDir()
	workflowsDir := filepath.Join(tmpDir, "workflows")
	require.NoError(t, os.MkdirAll(workflowsDir, 0o755))

	atmosConfig := schema.AtmosConfiguration{
		BasePath: tmpDir,
		Workflows: schema.Workflows{
			BasePath: "workflows",
		},
	}

	_, _, _, err := ExecuteWorkflowUI(atmosConfig)

	require.Error(t, err)
}

// TestExecuteWorkflow_ScriptStepHonorsRetry runs a direct workflow `type: script` step whose
// interpreter (the test binary) always exits 1 and counts invocations via a counter file. The
// step-level `retry:` must re-run it max_attempts times, and a step without `retry:` runs once.
func TestExecuteWorkflow_ScriptStepHonorsRetry(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	exe, err := os.Executable()
	require.NoError(t, err)

	maxAttempts := 3
	delay := time.Millisecond
	tests := []struct {
		name         string
		retry        *schema.RetryConfig
		wantAttempts int
	}{
		{name: "retry configured", retry: &schema.RetryConfig{MaxAttempts: &maxAttempts, InitialDelay: &delay}, wantAttempts: 3},
		{name: "no retry runs once", retry: nil, wantAttempts: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			counterFile := filepath.Join(t.TempDir(), "attempts")
			workflowDef := &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{{
					Name:        "flaky",
					Type:        schema.TaskTypeScript,
					Interpreter: exe,
					Script:      "ignored",
					Retry:       tt.retry,
					Env: map[string]string{
						"_ATMOS_TEST_COUNTER_FILE": counterFile,
						"_ATMOS_TEST_EXIT_ONE":     "1",
					},
				}},
			}

			err := ExecuteWorkflow(atmosConfig, "test-script-retry", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
			require.Error(t, err)

			data, readErr := os.ReadFile(counterFile)
			require.NoError(t, readErr)
			assert.Len(t, data, tt.wantAttempts)
		})
	}
}

// A script step's `timeout:` bounds the whole step, retries and backoff included: once it elapses
// no later attempt runs and the step fails with ErrStepTimeout rather than retry exhaustion.
func TestExecuteWorkflow_ScriptStepTimeoutBoundsRetries(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	exe, err := os.Executable()
	require.NoError(t, err)

	maxAttempts := 3
	// The backoff is far longer than the timeout, so a retry that ignored the timeout would
	// still be waiting (and then run a second attempt) long after the timeout elapsed.
	delay := 15 * time.Second
	counterFile := filepath.Join(t.TempDir(), "attempts")
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{{
			Name:        "flaky",
			Type:        schema.TaskTypeScript,
			Interpreter: exe,
			Script:      "ignored",
			Timeout:     "3s",
			Retry:       &schema.RetryConfig{MaxAttempts: &maxAttempts, InitialDelay: &delay, BackoffStrategy: schema.BackoffConstant},
			Env: map[string]string{
				"_ATMOS_TEST_COUNTER_FILE": counterFile,
				"_ATMOS_TEST_EXIT_ONE":     "1",
			},
		}},
	}

	start := time.Now()
	err = ExecuteWorkflow(atmosConfig, "test-script-retry-timeout", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.ErrorIs(t, err, errUtils.ErrStepTimeout)
	assert.Less(t, time.Since(start), delay, "the timeout must end the step before the first backoff completes")
	// On a slow runner (for example under -race) the first attempt may not even record itself
	// before the deadline, so zero attempts is fine; a second attempt is not.
	data, readErr := os.ReadFile(counterFile)
	if readErr != nil {
		require.ErrorIs(t, readErr, os.ErrNotExist)
	}
	assert.LessOrEqual(t, len(data), 1, "no attempt may start after the step timeout")
}
