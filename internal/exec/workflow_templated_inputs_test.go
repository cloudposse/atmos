package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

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
					Command:          "echo ran >> " + filepath.ToSlash(runLog),
					Type:             "shell",
					WorkingDirectory: tmpDir,
					Env:              tc.stepEnv,
					Inputs:           &schema.Inputs{Sources: []string{"builds/{{ .env.TARGET }}/**"}},
				}},
			}
			countRuns := func() int {
				content, readErr := os.ReadFile(runLog)
				if os.IsNotExist(readErr) {
					return 0
				}
				require.NoError(t, readErr)
				return len(strings.Split(strings.TrimSpace(string(content)), "\n"))
			}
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
			Command:          "echo ran > " + filepath.ToSlash(marker),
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
