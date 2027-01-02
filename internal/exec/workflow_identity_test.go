package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
	tests "github.com/cloudposse/atmos/tests"
)

func TestWorkflowWithIdentity_ShellCommand(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: spawns actual shell process")
	}

	// Use portable shell command that works in all environments.
	exitCmd := "echo test"

	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow with identity.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with identity",
		Steps: []schema.WorkflowStep{
			{
				Name:     "test-step-with-identity",
				Command:  exitCmd,
				Type:     "shell",
				Identity: "mock-identity",
			},
		},
	}

	// Execute the workflow.
	err = ExecuteWorkflow(atmosConfig, "test-workflow", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	// Should succeed with mock identity.
	assert.NoError(t, err)
}

func TestWorkflowWithIdentity_MultipleSteps(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: spawns actual shell process")
	}

	// Use portable shell command that works in all environments.
	exitCmd := "echo test"

	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow with multiple steps, some with identity, some without.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with mixed identity usage",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step-without-identity",
				Command: exitCmd,
				Type:    "shell",
			},
			{
				Name:     "step-with-mock-identity",
				Command:  exitCmd,
				Type:     "shell",
				Identity: "mock-identity",
			},
			{
				Name:     "step-with-mock-identity-2",
				Command:  exitCmd,
				Type:     "shell",
				Identity: "mock-identity-2",
			},
		},
	}

	// Execute the workflow.
	err = ExecuteWorkflow(atmosConfig, "test-workflow-mixed", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	// Should succeed with mock identities.
	assert.NoError(t, err)
}

func TestWorkflowWithIdentity_InvalidIdentity(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: requires auth configuration")
	}

	// Use portable shell command that works in all environments.
	exitCmd := "echo test"

	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow with an invalid identity.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with invalid identity",
		Steps: []schema.WorkflowStep{
			{
				Name:     "step-with-invalid-identity",
				Command:  exitCmd,
				Type:     "shell",
				Identity: "nonexistent-identity",
			},
		},
	}

	// Execute the workflow.
	err = ExecuteWorkflow(atmosConfig, "test-workflow-invalid", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	// Should fail with authentication error.
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "authentication failed")
}

func TestWorkflowWithIdentity_AtmosCommand(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: spawns actual atmos subprocess")
	}
	tests.RequireExecutable(t, "atmos", "executing atmos workflow steps")

	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow with identity for atmos command.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with identity for atmos command",
		Steps: []schema.WorkflowStep{
			{
				Name:     "test-atmos-with-identity",
				Command:  "version",
				Type:     "atmos",
				Identity: "mock-identity",
			},
		},
	}

	// Execute the workflow.
	err = ExecuteWorkflow(atmosConfig, "test-workflow-atmos", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	// Should succeed with mock identity.
	assert.NoError(t, err)
}

func TestWorkflowWithIdentity_DryRun(t *testing.T) {
	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow with identity.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with identity dry run",
		Steps: []schema.WorkflowStep{
			{
				Name:     "test-step-with-identity",
				Command:  "echo test",
				Type:     "shell",
				Identity: "mock-identity",
			},
		},
	}

	// Execute the workflow in dry-run mode.
	err = ExecuteWorkflow(atmosConfig, "test-workflow-dryrun", "test-workflow.yaml", workflowDefinition, true, "", "", "")

	// Should succeed in dry-run mode.
	assert.NoError(t, err)
}

func TestWorkflowWithIdentity_CommandLineOverride(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: spawns actual shell process")
	}

	// Use portable shell command that works in all environments.
	exitCmd := "echo test"

	// Set up test fixture with auth configuration.
	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	// Load atmos configuration.
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	// Define a test workflow WITHOUT identity in steps.
	workflowDefinition := &schema.WorkflowDefinition{
		Description: "Test workflow with command-line identity",
		Steps: []schema.WorkflowStep{
			{
				Name:    "step-without-identity",
				Command: exitCmd,
				Type:    "shell",
				// No identity specified in step
			},
		},
	}

	// Execute the workflow with command-line identity.
	err = ExecuteWorkflow(atmosConfig, "test-workflow-cmdline", "test-workflow.yaml", workflowDefinition, false, "", "", "mock-identity")

	// Should succeed with command-line identity applied to steps without their own identity.
	assert.NoError(t, err)
}

// brokenAuthConfig returns a configuration whose auth manager can't be created: the identity has
// no kind, so NewAuthManager rejects it.
func brokenAuthConfig() schema.AtmosConfiguration {
	return schema.AtmosConfiguration{Auth: schema.AuthConfig{
		Identities: map[string]schema.Identity{"broken": {Kind: ""}},
	}}
}

// TestWorkflowFailureHandlerIdentity_BrokenAuthDoesNotStopSuccessfulRun checks that an identity
// used only by a failure handler does not make a successful run depend on the auth configuration.
func TestWorkflowFailureHandlerIdentity_BrokenAuthDoesNotStopSuccessfulRun(t *testing.T) {
	workflowDefinition := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{Name: "build", Command: "echo build", Type: "shell"},
			{Name: "rollback", Command: "echo rollback", Type: "shell", Identity: "broken", When: schema.MustCondition("failure")},
		},
	}

	err := ExecuteWorkflow(brokenAuthConfig(), "test-broken-auth-handler", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	assert.NoError(t, err)
}

// TestWorkflowSuccessPathIdentity_BrokenAuthStopsRun keeps the startup failure for an identity on
// a step that runs on the success path.
func TestWorkflowSuccessPathIdentity_BrokenAuthStopsRun(t *testing.T) {
	workflowDefinition := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{Name: "deploy", Command: "echo deploy", Type: "shell", Identity: "broken"},
		},
	}

	err := ExecuteWorkflow(brokenAuthConfig(), "test-broken-auth-deploy", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
}

// TestWorkflowNestedIdentity_BrokenAuthStaysInBestEffortGroup checks that an identity used only
// by a nested child does not stop the workflow before it starts: the child fails inside its
// best-effort group, and its sibling and later steps still run.
func TestWorkflowNestedIdentity_BrokenAuthStaysInBestEffortGroup(t *testing.T) {
	tmpDir := t.TempDir()
	atmosConfig := brokenAuthConfig()
	atmosConfig.BasePath = tmpDir
	captureStepExecutor(t)
	deployLog := filepath.Join(tmpDir, "deploy.txt")
	siblingLog := filepath.Join(tmpDir, "sibling.txt")
	laterLog := filepath.Join(tmpDir, "later.txt")
	workflowDefinition := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{
				Name: "group", Type: schema.TaskTypeParallel, Fail: &schema.ParallelFailConfig{Mode: "best_effort"},
				Steps: []schema.WorkflowStep{
					{Name: "deploy", Command: appendLineCommand(t, deployLog), Type: "shell", Identity: "broken", WorkingDirectory: tmpDir},
					{Name: "sibling", Command: appendLineCommand(t, siblingLog), Type: "shell", WorkingDirectory: tmpDir},
				},
			},
			{Name: "later", Command: appendLineCommand(t, laterLog), Type: "shell", WorkingDirectory: tmpDir},
		},
	}

	err := ExecuteWorkflow(atmosConfig, "test-broken-auth-nested", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	assert.NotErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager, "the workflow starts")
	assert.NoFileExists(t, deployLog, "the child never runs without its identity")
	require.NotNil(t, capturedStepExecutor)
	deploy, ok := capturedStepExecutor.GetResult("deploy")
	require.True(t, ok, "the child's result is stored")
	assert.Equal(t, "failed", deploy.Metadata["status"])
	assert.Contains(t, deploy.Error, errUtils.ErrAuthManager.Error())
	assert.Equal(t, 1, countLines(t, siblingLog), "the independent sibling runs")
	assert.Equal(t, 1, countLines(t, laterLog), "the best-effort group keeps the child failure inside it")
}

// TestWorkflowFailureHandlerIdentity_RunsAfterFailure checks that a failure handler with an
// identity gets the auth manager and runs after an earlier step fails.
func TestWorkflowFailureHandlerIdentity_RunsAfterFailure(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: requires auth configuration")
	}

	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	marker := filepath.ToSlash(filepath.Join(t.TempDir(), "rollback.txt"))
	workflowDefinition := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{Name: "deploy", Command: "exit 1", Type: "shell"},
			{Name: "rollback", Command: "echo ran > '" + marker + "'", Type: "shell", Identity: "mock-identity", When: schema.MustCondition(`!cel status == "failure"`)},
		},
	}

	err = ExecuteWorkflow(atmosConfig, "test-failure-handler-identity", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	require.Error(t, err, "the deploy failure is still reported")
	assert.NotContains(t, err.Error(), "auth manager is not initialized")
	assert.FileExists(t, marker, "the failure handler ran with its identity")
}

// TestWorkflowKnownFalseFreshnessStepWithIdentitySkips checks that a step whose condition is false
// whatever its freshness facts are is skipped before its inputs render. The auth preflight creates
// no auth manager for it, so rendering an `.env` input with its identity would fail the workflow.
func TestWorkflowKnownFalseFreshnessStepWithIdentitySkips(t *testing.T) {
	tmpDir := t.TempDir()
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
	marker := filepath.Join(tmpDir, "ran.txt")
	workflowDefinition := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{{
			Name:             "sync",
			Command:          "echo ran > '" + filepath.ToSlash(marker) + "'",
			Type:             "shell",
			Identity:         "prod",
			WorkingDirectory: tmpDir,
			Env:              map[string]string{"INPUT_DIR": "src"},
			Inputs:           &schema.Inputs{Sources: []string{"{{ .env.INPUT_DIR }}/**"}},
			When:             schema.MustCondition(`!cel stack == "other" && checksum.changed`),
		}},
	}

	err := ExecuteWorkflow(atmosConfig, "test-known-false-freshness", "test-workflow.yaml", workflowDefinition, false, "dev", "", "")

	require.NoError(t, err)
	assert.NoFileExists(t, marker, "the step must be skipped")
}

// TestWorkflowWhenErrorKeepsEarlierStepFailure checks that a `when` that can't be evaluated
// stops the workflow with the earlier step failure kept in the returned error, both in the check
// made before rendering freshness declarations and in the full evaluation.
func TestWorkflowWhenErrorKeepsEarlierStepFailure(t *testing.T) {
	tests := []struct {
		name   string
		inputs *schema.Inputs
	}{
		{name: "check before rendering declarations", inputs: &schema.Inputs{Sources: []string{"src/**"}}},
		{name: "full evaluation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
			workflowDefinition := &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{
					{Name: "deploy", Command: "exit 3", Type: "shell", WorkingDirectory: tmpDir},
					{
						Name:             "notify",
						Command:          "echo notify",
						Type:             "shell",
						WorkingDirectory: tmpDir,
						Inputs:           tt.inputs,
						When: schema.MustCondition(map[string]any{"all": []any{
							`!cel status == "failure"`, "!cel env['MISSING'] == 'yes'", "!cel checksum.changed",
						}}),
					},
				},
			}

			err := ExecuteWorkflow(atmosConfig, "test-when-error", "test-workflow.yaml", workflowDefinition, false, "", "", "")

			require.Error(t, err)
			var exitErr errUtils.ExitCodeError
			require.ErrorAs(t, err, &exitErr, "the deploy failure must stay in the error: %v", err)
			assert.Equal(t, 3, exitErr.Code)
			assert.Contains(t, err.Error(), "MISSING")
		})
	}
}

// TestWorkflowWhenErrorAfterEnvFailureKeepsGoing records a step that fails on its environment as a
// step failure even when its `when` would fail full evaluation, so later failure handlers still run,
// and still reports the condition error.
func TestWorkflowWhenErrorAfterEnvFailureKeepsGoing(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src", "main.go"), []byte("v1"), 0o644))
	cleanupLog := filepath.Join(tmpDir, "cleanup.txt")
	workflowDefinition := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{
		{Name: "deploy", Command: "exit 3", Type: "shell", WorkingDirectory: tmpDir},
		{
			Name:             "notify",
			Command:          "echo notify",
			Type:             "shell",
			WorkingDirectory: tmpDir,
			Env:              map[string]string{"BROKEN": "{{ .env.HOME | noSuchTemplateFunction }}"},
			Inputs:           &schema.Inputs{Sources: []string{"src/**"}},
			When: schema.MustCondition(map[string]any{"all": []any{
				`!cel status == "failure"`, "!cel env['MISSING'] == 'yes'", "!cel checksum.changed",
			}}),
		},
		{
			Name:             "cleanup",
			Command:          appendLineCommand(t, cleanupLog),
			Type:             "shell",
			WorkingDirectory: tmpDir,
			When:             schema.MustCondition(`!cel status == "failure"`),
		},
	}}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "test-when-error-env", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	require.Error(t, err)
	var exitErr errUtils.ExitCodeError
	require.ErrorAs(t, err, &exitErr, "the deploy failure must stay in the error: %v", err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "notify fails on its environment")
	assert.Contains(t, err.Error(), "MISSING", "the condition error found before rendering is reported")
	assert.Equal(t, 1, countLines(t, cleanupLog), "the failure handler after notify still runs")
}

// TestWorkflowFatalRenderErrorKeepsEarlierStepFailure keeps an earlier step failure in the error
// when a later step's freshness declarations fail to render.
func TestWorkflowFatalRenderErrorKeepsEarlierStepFailure(t *testing.T) {
	tmpDir := t.TempDir()
	workflowDefinition := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{
		{Name: "deploy", Command: "exit 3", Type: "shell", WorkingDirectory: tmpDir},
		{
			Name:             "notify",
			Command:          "echo notify",
			Type:             "shell",
			WorkingDirectory: tmpDir,
			Inputs:           &schema.Inputs{Sources: []string{"{{ .missing.key }}"}},
			When:             schema.MustCondition(`!cel status == "failure" && checksum.changed`),
		},
	}}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "test-fatal-render", "test-workflow.yaml", workflowDefinition, false, "", "", "")

	require.Error(t, err)
	var exitErr errUtils.ExitCodeError
	require.ErrorAs(t, err, &exitErr, "the deploy failure must stay in the error: %v", err)
	assert.Equal(t, 3, exitErr.Code)
	assert.NotErrorIs(t, err, errUtils.ErrFreshnessEnvResolve, "the render error is fatal, not a step failure")
	assert.ErrorContains(t, err, "missing", "the render error stays in the error")
}

// TestComponentAuthManager checks the adapter: component lookups get the manager only when the
// workflow's auth need shares it with them.
func TestComponentAuthManager(t *testing.T) {
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	assert.Equal(t, manager, componentAuthManager(manager, workflowPkg.AuthNeeded), "a success-path identity shares the manager")
	assert.Nil(t, componentAuthManager(manager, workflowPkg.AuthNeededAfterFailure), "failure-only identities")
	assert.Nil(t, componentAuthManager(nil, workflowPkg.AuthNeeded), "no manager")
}
