package exec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
)

// appendLineCommand returns a shell command that appends the line "ran" to path. The path is quoted for the
// in-process shell, so a temp dir containing spaces or shell metacharacters still works.
func appendLineCommand(t *testing.T, path string) string {
	t.Helper()
	quoted, err := syntax.Quote(filepath.ToSlash(path), syntax.LangBash)
	require.NoError(t, err)
	return "echo ran >> " + quoted
}

// countLines returns the number of non-empty lines in the file at path, or 0 when it is absent.
func countLines(t *testing.T, path string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	trimmed := strings.TrimSpace(string(content))
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

// TestExecuteWorkflow_TemplatedInputsSources verifies that a workflow step's inputs.sources
// renders with the same {{ .env.* }} data its command sees -- step-level env, workflow-level env,
// and the process environment -- so the checksum tracks the selected file: the first run
// executes, an unchanged run skips, editing an unselected file still skips, and editing the
// selected file runs the step again.
func TestExecuteWorkflow_TemplatedInputsSources(t *testing.T) {
	cases := []struct {
		name        string
		stepEnv     map[string]string
		workflowEnv map[string]string
		processEnv  map[string]string
	}{
		{name: "step env", stepEnv: map[string]string{"TARGET": "api"}},
		{name: "workflow env", workflowEnv: map[string]string{"TARGET": "api"}},
		{name: "process env", processEnv: map[string]string{"TARGET": "api"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stacksPath := "../../tests/fixtures/scenarios/workflows"
			t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
			t.Setenv("ATMOS_BASE_PATH", stacksPath)
			for key, value := range tc.processEnv {
				t.Setenv(key, value)
			}
			atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
			require.NoError(t, err)
			tmpDir := t.TempDir()
			atmosConfig.BasePath = tmpDir

			selected := filepath.Join(tmpDir, "builds", "api", "main.go")
			unselected := filepath.Join(tmpDir, "builds", "web", "main.go")
			for _, path := range []string{selected, unselected} {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
			}
			runLog := filepath.Join(tmpDir, "run.txt")

			workflowDef := &schema.WorkflowDefinition{
				Env: tc.workflowEnv,
				Steps: []schema.WorkflowStep{{
					Name:             "compile",
					Command:          appendLineCommand(t, runLog),
					Type:             "shell",
					WorkingDirectory: tmpDir,
					Env:              tc.stepEnv,
					Inputs:           &schema.Inputs{Sources: []string{"builds/{{ .env.TARGET }}/**"}},
				}},
			}
			countRuns := func() int { return countLines(t, runLog) }
			run := func() {
				require.NoError(t, ExecuteWorkflow(atmosConfig, "templated-inputs", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
			}

			run()
			assert.Equal(t, 1, countRuns(), "first run must execute")
			run()
			assert.Equal(t, 1, countRuns(), "unchanged second run must skip")
			require.NoError(t, os.WriteFile(unselected, []byte("v2"), 0o644))
			run()
			assert.Equal(t, 1, countRuns(), "editing a file the template does not select must still skip")
			require.NoError(t, os.WriteFile(selected, []byte("v2"), 0o644))
			run()
			assert.Equal(t, 2, countRuns(), "editing the selected file must run the step again")
		})
	}
}

// TestExecuteWorkflow_TemplatedInputsRenderErrorFails verifies that an inputs.sources template that
// fails to render fails the workflow with the freshness path error before the step runs.
func TestExecuteWorkflow_TemplatedInputsRenderErrorFails(t *testing.T) {
	tmpDir := t.TempDir()
	marker := filepath.Join(tmpDir, "marker.txt")
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{{
			Name:             "compile",
			Command:          appendLineCommand(t, marker),
			Type:             "shell",
			WorkingDirectory: tmpDir,
			Inputs:           &schema.Inputs{Sources: []string{"builds/{{ .env.TARGET | noSuchTemplateFunction }}/**"}},
		}},
	}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "templated-inputs-error", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
	assert.Contains(t, err.Error(), `step "compile"`)
	assert.Contains(t, err.Error(), "inputs.sources")
	assert.NoFileExists(t, marker)
}

// TestExecuteWorkflow_TemplatedInputsEnvErrorFailsStep verifies that when a workflow env value
// fails to render, the step fails instead of rendering its inputs.sources against the base
// environment, where a checksum cached for another path would skip the step and report success.
func TestExecuteWorkflow_TemplatedInputsEnvErrorFailsStep(t *testing.T) {
	t.Setenv("TARGET", "api")
	tmpDir := filepath.Join(t.TempDir(), "dir with space")
	require.NoError(t, os.MkdirAll(tmpDir, 0o755))
	for _, target := range []string{"api", "web"} {
		path := filepath.Join(tmpDir, "builds", target, "main.go")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
	}
	runLog := filepath.Join(tmpDir, "run.txt")
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
	workflowDef := func(env map[string]string) *schema.WorkflowDefinition {
		return &schema.WorkflowDefinition{
			Env: env,
			Steps: []schema.WorkflowStep{{
				Name:             "compile",
				Command:          appendLineCommand(t, runLog),
				Type:             "shell",
				WorkingDirectory: tmpDir,
				Inputs:           &schema.Inputs{Sources: []string{"builds/{{ .env.TARGET }}/**"}},
			}},
		}
	}

	// Cache the checksum of builds/api, the path the base environment selects.
	require.NoError(t, ExecuteWorkflow(atmosConfig, "templated-inputs-env", "/path/to/workflow.yaml", workflowDef(nil), false, "", "", ""))
	require.Equal(t, 1, countLines(t, runLog), "first run must execute")

	broken := map[string]string{"TARGET": "web", "OTHER": "{{ .env.TARGET | noSuchTemplateFunction }}"}
	err := ExecuteWorkflow(atmosConfig, "templated-inputs-env", "/path/to/workflow.yaml", workflowDef(broken), false, "", "", "")

	require.Error(t, err, "a workflow env value that fails to render must fail the step, not skip it")
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `step "compile"`)
	assert.Equal(t, 1, countLines(t, runLog), "the step must not run with a partially resolved environment")
}

// TestExecuteWorkflow_TemplatedInputsUseStepStack verifies that {{ .flags.stack }} in inputs.sources
// renders with each step's own effective stack, never an empty or earlier step's stack, so each
// step hashes its own file.
func TestExecuteWorkflow_TemplatedInputsUseStepStack(t *testing.T) {
	tmpDir := t.TempDir()
	dev := filepath.Join(tmpDir, "configs", "dev.yaml")
	prod := filepath.Join(tmpDir, "configs", "prod.yaml")
	for _, path := range []string{dev, prod} {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
	}
	devLog := filepath.Join(tmpDir, "dev-runs.txt")
	prodLog := filepath.Join(tmpDir, "prod-runs.txt")
	step := func(name, stack, runLog string) schema.WorkflowStep {
		return schema.WorkflowStep{
			Name:             name,
			Command:          appendLineCommand(t, runLog),
			Type:             "shell",
			Stack:            stack,
			WorkingDirectory: tmpDir,
			Inputs:           &schema.Inputs{Sources: []string{"configs/{{ .flags.stack }}.yaml"}},
		}
	}
	workflowDef := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{
		step("deploy-dev", "dev", devLog),
		step("deploy-prod", "prod", prodLog),
	}}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
	run := func() {
		require.NoError(t, ExecuteWorkflow(atmosConfig, "templated-inputs-stack", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	}

	run()
	assert.Equal(t, 1, countLines(t, devLog), "first run must execute the dev step")
	assert.Equal(t, 1, countLines(t, prodLog), "first run must execute the prod step")
	run()
	assert.Equal(t, 1, countLines(t, devLog), "unchanged run must skip the dev step")
	assert.Equal(t, 1, countLines(t, prodLog), "unchanged run must skip the prod step")

	require.NoError(t, os.WriteFile(prod, []byte("v2"), 0o644))
	run()
	assert.Equal(t, 1, countLines(t, devLog), "editing the prod config must not rerun the dev step")
	assert.Equal(t, 2, countLines(t, prodLog), "editing the prod config must rerun the prod step")

	require.NoError(t, os.WriteFile(dev, []byte("v2"), 0o644))
	run()
	assert.Equal(t, 2, countLines(t, devLog), "editing the dev config must rerun the dev step")
	assert.Equal(t, 2, countLines(t, prodLog), "editing the dev config must not rerun the prod step")
}

// TestExecuteWorkflow_FalseWhenSkipsBeforeEnvRender verifies that a step whose explicit `when:`
// is false regardless of freshness facts is skipped before its environment renders: a broken env
// template on a step that never runs must not fail the workflow or flip the status that a later
// default-success step checks.
func TestExecuteWorkflow_FalseWhenSkipsBeforeEnvRender(t *testing.T) {
	cases := []struct {
		name string
		when schema.Condition
	}{
		{name: "never predicate", when: schema.MustCondition("never")},
		{name: "CEL without freshness facts", when: schema.MustCondition("!cel 1 == 2")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "src"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src", "main.go"), []byte("v1"), 0o644))
			skippedLog := filepath.Join(tmpDir, "skipped.txt")
			laterLog := filepath.Join(tmpDir, "later.txt")
			workflowDef := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{
				{
					Name:             "skipped",
					Command:          appendLineCommand(t, skippedLog),
					Type:             "shell",
					WorkingDirectory: tmpDir,
					When:             tc.when,
					Env:              map[string]string{"BROKEN": "{{ .env.HOME | noSuchTemplateFunction }}"},
					Inputs:           &schema.Inputs{Sources: []string{"src/**"}},
				},
				{
					Name:             "later",
					Command:          appendLineCommand(t, laterLog),
					Type:             "shell",
					WorkingDirectory: tmpDir,
				},
			}}
			atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

			err := ExecuteWorkflow(atmosConfig, "false-when", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

			require.NoError(t, err, "a step skipped by `when:` must not render its environment")
			assert.NoFileExists(t, skippedLog)
			assert.Equal(t, 1, countLines(t, laterLog), "a later default-success step must still run")
		})
	}
}

// TestExecuteWorkflow_RunnableStepEnvErrorFails verifies that a step whose explicit `when:` holds
// without freshness facts still fails on an env template error, since it would run.
func TestExecuteWorkflow_RunnableStepEnvErrorFails(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src", "main.go"), []byte("v1"), 0o644))
	runLog := filepath.Join(tmpDir, "run.txt")
	workflowDef := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{{
		Name:             "compile",
		Command:          appendLineCommand(t, runLog),
		Type:             "shell",
		WorkingDirectory: tmpDir,
		When:             schema.MustCondition("!cel 1 == 1"),
		Env:              map[string]string{"BROKEN": "{{ .env.HOME | noSuchTemplateFunction }}"},
		Inputs:           &schema.Inputs{Sources: []string{"src/**"}},
	}}}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}

	err := ExecuteWorkflow(atmosConfig, "runnable-env-error", "/path/to/workflow.yaml", workflowDef, false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.NoFileExists(t, runLog)
}

// TestExecuteWorkflow_UnchangedInputsEnvErrorFails verifies that a step whose implicit
// checksum.changed condition would skip it (its inputs are unchanged) still fails on an env
// template error, because the condition needs the rendered freshness facts.
func TestExecuteWorkflow_UnchangedInputsEnvErrorFails(t *testing.T) {
	tmpDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src", "main.go"), []byte("v1"), 0o644))
	runLog := filepath.Join(tmpDir, "run.txt")
	workflowDef := func(env map[string]string) *schema.WorkflowDefinition {
		return &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{{
			Name:             "compile",
			Command:          appendLineCommand(t, runLog),
			Type:             "shell",
			WorkingDirectory: tmpDir,
			Env:              env,
			Inputs:           &schema.Inputs{Sources: []string{"src/**"}},
		}}}
	}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
	require.NoError(t, ExecuteWorkflow(atmosConfig, "unchanged-env-error", "/path/to/workflow.yaml", workflowDef(nil), false, "", "", ""))
	require.Equal(t, 1, countLines(t, runLog))

	broken := map[string]string{"BROKEN": "{{ .env.HOME | noSuchTemplateFunction }}"}
	err := ExecuteWorkflow(atmosConfig, "unchanged-env-error", "/path/to/workflow.yaml", workflowDef(broken), false, "", "", "")

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Equal(t, 1, countLines(t, runLog))
}

// TestExecuteWorkflow_DryRunDoesNotRecordFreshness verifies that a dry run, which executes no
// command, does not record the step as up to date: the next live run still executes it.
func TestExecuteWorkflow_DryRunDoesNotRecordFreshness(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir

	src := filepath.Join(tmpDir, "src", "a.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(src), 0o755))
	require.NoError(t, os.WriteFile(src, []byte("v1"), 0o644))
	runLog := filepath.Join(tmpDir, "run.txt")
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{{
			Name:             "compile",
			Command:          appendLineCommand(t, runLog),
			Type:             "shell",
			WorkingDirectory: tmpDir,
			Inputs:           &schema.Inputs{Sources: []string{`{{ "src" }}/*.txt`}},
		}},
	}

	require.NoError(t, ExecuteWorkflow(atmosConfig, "dry-run-freshness", "/path/to/workflow.yaml", workflowDef, true, "", "", ""))
	assert.Equal(t, 0, countLines(t, runLog), "a dry run executes nothing")
	require.NoError(t, ExecuteWorkflow(atmosConfig, "dry-run-freshness", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	assert.Equal(t, 1, countLines(t, runLog), "the live run after a dry run must execute")
	require.NoError(t, ExecuteWorkflow(atmosConfig, "dry-run-freshness", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	assert.Equal(t, 1, countLines(t, runLog), "the live run records freshness, so the next run skips")
}

// TestExecuteWorkflow_TemplatedInputsEnvUsesStepStack verifies that a step env value reading
// {{ .flags.stack }} renders with the step's own stack when it selects the step's inputs.sources,
// not with the stack of the step before it. The api step's TARGET must select api.lock, so
// editing web.lock leaves it skipped and editing api.lock runs it again.
func TestExecuteWorkflow_TemplatedInputsEnvUsesStepStack(t *testing.T) {
	tmpDir := t.TempDir()
	apiLock := filepath.Join(tmpDir, "api.lock")
	webLock := filepath.Join(tmpDir, "web.lock")
	for _, path := range []string{apiLock, webLock} {
		require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
	}
	webLog := filepath.Join(tmpDir, "web-runs.txt")
	apiLog := filepath.Join(tmpDir, "api-runs.txt")
	workflowDef := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{
		{Name: "web", Command: appendLineCommand(t, webLog), Type: "shell", Stack: "web", WorkingDirectory: tmpDir},
		{
			Name:             "api",
			Command:          appendLineCommand(t, apiLog),
			Type:             "shell",
			Stack:            "api",
			WorkingDirectory: tmpDir,
			Env:              map[string]string{"TARGET": "{{ .flags.stack }}"},
			Inputs:           &schema.Inputs{Sources: []string{"{{ .env.TARGET }}.lock"}},
		},
	}}
	atmosConfig := schema.AtmosConfiguration{BasePath: tmpDir}
	run := func() {
		require.NoError(t, ExecuteWorkflow(atmosConfig, "templated-inputs-env-stack", "/path/to/workflow.yaml", workflowDef, false, "", "", ""))
	}

	run()
	run()
	require.Equal(t, 1, countLines(t, apiLog), "precondition: an unchanged run skips the api step")

	require.NoError(t, os.WriteFile(webLock, []byte("v2"), 0o644))
	run()
	assert.Equal(t, 1, countLines(t, apiLog), "editing web.lock must not rerun the api step")

	require.NoError(t, os.WriteFile(apiLock, []byte("v2"), 0o644))
	run()
	assert.Equal(t, 2, countLines(t, apiLog), "editing api.lock must rerun the api step")
	assert.Equal(t, 4, countLines(t, webLog), "the web step has no inputs and runs every time")
}

// renderWorkflowFreshnessDeclarations renders declared the way ExecuteWorkflow does, with the shared
// executor's variables and the step environment prepareStepEnvironment assembles.
func renderWorkflowFreshnessDeclarations(step *schema.WorkflowStep, env *workflowPkg.WorkflowFreshnessEnv, authManager authTypes.AuthManager, declared freshness.StepDeclarations) (freshness.StepDeclarations, error) {
	return workflowPkg.RenderWorkflowFreshness(stepExecutorVariables(), step, workflowStepFreshnessEnv(context.Background(), step.Type, step, authManager, env), declared)
}

// TestRenderWorkflowFreshnessDeclarations_IdentityEnv verifies that a step with an identity renders
// patterns that read {{ .env.* }} with the identity's environment, which replaces keys such as
// AWS_PROFILE exactly as it does when the step runs, and that a step whose patterns read no env
// value never prepares the identity.
func TestRenderWorkflowFreshnessDeclarations_IdentityEnv(t *testing.T) {
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)
	initStepExecutorWithStages(&schema.WorkflowDefinition{})
	step := &schema.WorkflowStep{Name: "build", Type: "shell"}
	baseEnv := []string{"AWS_PROFILE=old"}

	t.Run("identity environment replaces the inherited value", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		manager := authTypes.NewMockAuthManager(ctrl)
		manager.EXPECT().GetCachedCredentials(gomock.Any(), "build").Return(&authTypes.WhoamiInfo{}, nil)
		manager.EXPECT().PrepareShellEnvironment(gomock.Any(), "build", gomock.Any()).
			DoAndReturn(func(_ any, _ string, env []string) ([]string, error) {
				return append(env, "AWS_PROFILE=build"), nil
			})
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.AWS_PROFILE }}.lock"}}}
		params := workflowPkg.WorkflowFreshnessEnv{BaseEnv: baseEnv, Identity: "build"}

		got, err := renderWorkflowFreshnessDeclarations(step, &params, manager, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"build.lock"}, got.Inputs.Sources)
	})

	t.Run("patterns that read no env value do not prepare the identity", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		manager := authTypes.NewMockAuthManager(ctrl) // Any call fails the test.
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .flags.stack }}.lock", "main.go"}}}
		params := workflowPkg.WorkflowFreshnessEnv{BaseEnv: baseEnv, Stack: "dev", Identity: "build"}

		got, err := renderWorkflowFreshnessDeclarations(step, &params, manager, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"dev.lock", "main.go"}, got.Inputs.Sources)
		assert.Equal(t, "build", params.Identity, "the caller's params keep the identity for a later render")
	})

	t.Run("an identity environment that cannot be prepared fails the step", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		manager := authTypes.NewMockAuthManager(ctrl)
		manager.EXPECT().GetCachedCredentials(gomock.Any(), "build").Return(&authTypes.WhoamiInfo{}, nil)
		manager.EXPECT().PrepareShellEnvironment(gomock.Any(), "build", gomock.Any()).Return(nil, errors.New("boom"))
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.AWS_PROFILE }}.lock"}}}
		params := workflowPkg.WorkflowFreshnessEnv{BaseEnv: baseEnv, Identity: "build"}

		_, err := renderWorkflowFreshnessDeclarations(step, &params, manager, declared)
		require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	})

	t.Run("a step without an identity keeps the inherited value", func(t *testing.T) {
		declared := freshness.StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.AWS_PROFILE }}.lock"}}}
		got, err := renderWorkflowFreshnessDeclarations(step, &workflowPkg.WorkflowFreshnessEnv{BaseEnv: baseEnv}, nil, declared)
		require.NoError(t, err)
		assert.Equal(t, []string{"old.lock"}, got.Inputs.Sources)
	})
}

// TestExecuteWorkflow_TemplatedInputsAfterDependencyWorkflow verifies that inputs.sources renders
// with the parent workflow's own step outputs after a dependencies.workflows entry has run in-process
// and reset the shared step executor. Rendering against the shared executor would lose the parent's
// {{ .steps.* }} data and fail the workflow with a missing-key error.
func TestExecuteWorkflow_TemplatedInputsAfterDependencyWorkflow(t *testing.T) {
	if !t.Run("subprocess prerequisite", requireWorkflowOutputHelper) {
		return
	}
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)

	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir
	atmosConfig.Workflows.BasePath = ""

	manifest := `
workflows:
  prep:
    steps:
      - command: "echo prep"
        type: shell
  build:
    dependencies:
      workflows:
        - prep
`
	workflowPath := filepath.Join(tmpDir, "dependency-inputs.yaml")
	require.NoError(t, os.WriteFile(workflowPath, []byte(manifest), 0o644))
	workflowConfig, err := LoadWorkflowConfig(&schema.AtmosConfiguration{}, workflowPath)
	require.NoError(t, err)
	buildDef := workflowConfig["build"]

	exePath, err := os.Executable()
	require.NoError(t, err)
	producer, err := syntax.Quote(filepath.ToSlash(exePath), syntax.LangBash)
	require.NoError(t, err)
	source := filepath.Join(tmpDir, "builds", "api", "main.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(source), 0o755))
	require.NoError(t, os.WriteFile(source, []byte("v1"), 0o644))
	runLog := filepath.Join(tmpDir, "run.txt")
	buildDef.Steps = []schema.WorkflowStep{
		{Name: "pick", Type: "shell", Command: producer, Env: map[string]string{"_ATMOS_TEST_STDOUT": "api"}},
		{
			Name:             "compile",
			Type:             "shell",
			Command:          appendLineCommand(t, runLog),
			WorkingDirectory: tmpDir,
			Inputs:           &schema.Inputs{Sources: []string{"builds/{{ .steps.pick.value }}/**"}},
		},
	}

	run := func() {
		require.NoError(t, ExecuteWorkflow(atmosConfig, "build", workflowPath, &buildDef, false, "", "", ""))
	}
	run()
	assert.Equal(t, 1, countLines(t, runLog), "first run must execute")
	run()
	assert.Equal(t, 1, countLines(t, runLog), "unchanged second run must skip")
	require.NoError(t, os.WriteFile(source, []byte("v2"), 0o644))
	run()
	assert.Equal(t, 2, countLines(t, runLog), "editing the selected file must run the step again")
}

// TestExecuteWorkflow_ArtifactLockTimeoutFailsTheStep verifies that an artifact lock wait that
// reaches the step's `timeout:` fails the step through the normal failure path: the step's command
// does not run, `continue:` forgives the failure so later steps run, and without `continue:` the
// workflow fails with a step timeout.
func TestExecuteWorkflow_ArtifactLockTimeoutFailsTheStep(t *testing.T) {
	t.Setenv(freshness.ArtifactLocksEnv, "")
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	tmpDir := t.TempDir()
	atmosConfig.BasePath = tmpDir

	// Another run holds the lock for the artifact the step declares.
	declared := freshness.StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out.txt"}}}
	holder, err := freshness.LockArtifacts(t.Context(), declared, freshness.StepIdentity{
		BaseDir: tmpDir, StateDir: freshness.StateDir(tmpDir), StepName: "holder",
	})
	require.NoError(t, err)
	defer holder.Release()

	lockedLog := filepath.Join(tmpDir, "locked.txt")
	// Each subtest passes its own log for the step after the timeout, so neither depends on what the
	// other wrote.
	workflowFor := func(continueCondition schema.Condition, afterLog string) *schema.WorkflowDefinition {
		return &schema.WorkflowDefinition{
			Steps: []schema.WorkflowStep{
				{
					Name: "build", Type: "shell", WorkingDirectory: tmpDir, Timeout: "50ms",
					Command:   appendLineCommand(t, lockedLog),
					Artifacts: &schema.Artifacts{Paths: []string{"out.txt"}},
					Continue:  continueCondition,
				},
				{Name: "after", Type: "shell", Command: appendLineCommand(t, afterLog)},
			},
		}
	}

	t.Run("continue forgives the timeout and the next step runs", func(t *testing.T) {
		afterLog := filepath.Join(tmpDir, "after-continue.txt")
		err := ExecuteWorkflow(atmosConfig, "lock-timeout-continue", "/path/to/workflow.yaml",
			workflowFor(schema.MustCondition(schema.ConditionPredicateAlways), afterLog), false, "", "", "")
		require.NoError(t, err)
		assert.Equal(t, 0, countLines(t, lockedLog), "the step whose lock wait timed out does not run")
		assert.Equal(t, 1, countLines(t, afterLog), "the step after the forgiven failure runs")
	})

	t.Run("without continue the workflow fails with a step timeout", func(t *testing.T) {
		afterLog := filepath.Join(tmpDir, "after-fail.txt")
		err := ExecuteWorkflow(atmosConfig, "lock-timeout-fail", "/path/to/workflow.yaml",
			workflowFor(schema.Condition{}, afterLog), false, "", "", "")
		require.ErrorIs(t, err, errUtils.ErrStepTimeout)
		require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactLock)
		assert.Equal(t, 0, countLines(t, lockedLog))
		assert.Equal(t, 0, countLines(t, afterLog), "the next step is skipped after an unforgiven failure")
	})
}
