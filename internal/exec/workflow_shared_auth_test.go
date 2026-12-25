package exec

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"mvdan.cc/sh/v3/syntax"

	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestPrepareExtendedStepExecutorReplacesStepEnv checks that a step without an identity does not
// inherit credential variables an earlier step's identity prepared in the run's executor.
func TestPrepareExtendedStepExecutorReplacesStepEnv(t *testing.T) {
	executor := stepPkg.NewStepExecutor()
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	workflow := &schema.WorkflowDefinition{}

	recovery := prepareExtendedStepExecutor(workflow, []string{"BASE=1", "AWS_SECRET_ACCESS_KEY=recovery"}, extendedStepOptions{
		Executor: executor, AuthManager: manager, Identity: "prod", EnvironmentIdentity: "prod",
	})
	require.Equal(t, "recovery", recovery.Env["AWS_SECRET_ACCESS_KEY"], "the identity step runs with its credentials")

	script := prepareExtendedStepExecutor(workflow, []string{"BASE=1"}, extendedStepOptions{Executor: executor, AuthManager: manager})

	assert.NotContains(t, script.Env, "AWS_SECRET_ACCESS_KEY", "a later identity-free step must not keep another step's credentials")
	assert.Equal(t, "1", script.Env["BASE"])
	templateEnv, ok := script.TemplateData()["env"].(map[string]string)
	require.True(t, ok)
	assert.NotContains(t, templateEnv, "AWS_SECRET_ACCESS_KEY", "templates must not render another step's credentials either")
	assert.Equal(t, "1", templateEnv["BASE"])
}

// TestExecuteWorkflowRendersFreshnessWithoutThePreviousStepEnv checks that a step's freshness
// declarations, rendered before the step runs, see the step's own environment too: the step env
// value they read must not render the previous step's environment.
func TestExecuteWorkflowRendersFreshnessWithoutThePreviousStepEnv(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	atmosConfig.Workflows.BasePath = ""

	// COPIED renders `.missing` (an error) only when the previous step's value is visible.
	manifest := `
workflows:
  render:
    steps:
      - name: recovery
        type: linebreak
        env:
          ATMOS_TEST_EARLIER_SECRET: earlier-secret
      - name: build
        type: linebreak
        env:
          COPIED: '{{ if index .env "ATMOS_TEST_EARLIER_SECRET" }}{{ .missing.value }}{{ end }}sources'
        inputs:
          sources:
            - '{{ .env.COPIED }}/*.txt'
`
	workflowPath := filepath.Join(tmpDir, "render.yaml")
	require.NoError(t, os.WriteFile(workflowPath, []byte(manifest), 0o644))
	workflowConfig, err := LoadWorkflowConfig(&schema.AtmosConfiguration{}, workflowPath)
	require.NoError(t, err)
	def := workflowConfig["render"]

	assert.NoError(t, ExecuteWorkflow(atmosConfig, "render", workflowPath, &def, false, "", "", ""),
		"freshness rendering must not see the previous step's environment")
}

// TestExecuteWorkflowKeepsEnvStepValuesAboveTheBaseEnv checks that a value an env step publishes
// only for templates (export: false) still wins over the same key in the base environment when a
// later step's env values render, the way it did right after the env step ran.
func TestExecuteWorkflowKeepsEnvStepValuesAboveTheBaseEnv(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	t.Setenv("ATMOS_TEST_SELECTOR", "base")
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	atmosConfig.Workflows.BasePath = ""
	logPath, err := syntax.Quote(filepath.ToSlash(filepath.Join(tmpDir, "rendered.txt")), syntax.LangBash)
	require.NoError(t, err)

	manifest := `
workflows:
  render:
    steps:
      - name: publish
        type: env
        export: false
        vars:
          ATMOS_TEST_SELECTOR: published
      - name: script
        type: shell
        env:
          COPIED: '{{ .env.ATMOS_TEST_SELECTOR }}'
        command: echo "selector=[$COPIED]" >> ` + logPath + `
`
	workflowPath := filepath.Join(tmpDir, "render.yaml")
	require.NoError(t, os.WriteFile(workflowPath, []byte(manifest), 0o644))
	workflowConfig, err := LoadWorkflowConfig(&schema.AtmosConfiguration{}, workflowPath)
	require.NoError(t, err)
	def := workflowConfig["render"]

	require.NoError(t, ExecuteWorkflow(atmosConfig, "render", workflowPath, &def, false, "", "", ""))

	content, err := os.ReadFile(filepath.Join(tmpDir, "rendered.txt"))
	require.NoError(t, err)
	assert.Equal(t, "selector=[published]", strings.TrimSpace(string(content)))
}

// TestExecuteWorkflowRendersStepsWithoutThePreviousStepEnv checks that a step's env values and
// command render against the step's own environment. The first step's environment (standing in
// for an identity's credentials) must not reach the next step's rendered env value or command,
// while a value an env step published for later steps still does.
func TestExecuteWorkflowRendersStepsWithoutThePreviousStepEnv(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	atmosConfig.Workflows.BasePath = ""
	logPath, err := syntax.Quote(filepath.ToSlash(filepath.Join(tmpDir, "rendered.txt")), syntax.LangBash)
	require.NoError(t, err)

	manifest := `
workflows:
  render:
    steps:
      - name: publish
        type: env
        vars:
          REGION: use1
      - name: recovery
        type: linebreak
        env:
          ATMOS_TEST_EARLIER_SECRET: earlier-secret
      - name: script
        type: shell
        env:
          COPIED: 'copied=[{{ index .env "ATMOS_TEST_EARLIER_SECRET" }}]'
        command: echo "$COPIED command=[{{ index .env "ATMOS_TEST_EARLIER_SECRET" }}] region=[{{ .env.REGION }}]" >> ` + logPath + `
`
	workflowPath := filepath.Join(tmpDir, "render.yaml")
	require.NoError(t, os.WriteFile(workflowPath, []byte(manifest), 0o644))
	workflowConfig, err := LoadWorkflowConfig(&schema.AtmosConfiguration{}, workflowPath)
	require.NoError(t, err)
	def := workflowConfig["render"]

	require.NoError(t, ExecuteWorkflow(atmosConfig, "render", workflowPath, &def, false, "", "", ""))

	content, err := os.ReadFile(filepath.Join(tmpDir, "rendered.txt"))
	require.NoError(t, err)
	line := strings.TrimSpace(string(content))
	assert.NotContains(t, line, "earlier-secret", "a later step must not render the previous step's environment")
	assert.Contains(t, line, "region=[use1]", "an env step's value stays available to later templates")
}

// TestCustomCommandControlChildPreparesEnvWithItsContext checks that a custom command's parallel or
// matrix child prepares its identity environment with the child's context: once the group cancels
// the child, it stops before logging in.
func TestCustomCommandControlChildPreparesEnvWithItsContext(t *testing.T) {
	manager := authtypes.NewMockAuthManager(gomock.NewController(t)) // Any login call fails the test.
	executor := newCustomCommandControlExecutor(&CustomCommandControlContext{AuthManager: manager, Executor: stepPkg.NewStepExecutor()})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := executor.PrepareEnv(ctx, []string{"BASE=1"}, "prod", "deploy", nil, nil)

	require.ErrorIs(t, err, context.Canceled)
}
