package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"mvdan.cc/sh/v3/syntax"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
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
