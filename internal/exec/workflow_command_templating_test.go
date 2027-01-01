package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestWorkflowCommandSupportsTemplating(t *testing.T) {
	tests := []struct {
		commandType string
		want        bool
	}{
		{"shell", true},
		{"atmos", true},
		{schema.TaskTypeExec, true},
		{"choose", false},
		{"parallel", false},
		{"container", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.commandType, func(t *testing.T) {
			assert.Equal(t, tt.want, workflowCommandSupportsTemplating(tt.commandType))
		})
	}
}

func TestResolveWorkflowStepCommand(t *testing.T) {
	captureStepExecutor(t)

	t.Run("no executor state returns the command unchanged", func(t *testing.T) {
		captureStepExecutor(t)
		got, err := resolveWorkflowStepCommand(capturedStepExecutor, "echo hi", nil)
		require.NoError(t, err)
		assert.Equal(t, "echo hi", got)
	})

	t.Run("resolves prior step results and step env overlay", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		capturedStepExecutor.Variables().Set("account", stepPkg.NewStepResult("prod"))

		got, err := resolveWorkflowStepCommand(capturedStepExecutor,
			`deploy {{ .steps.account.value }} region={{ .env.ATMOS_TEST_OVERLAY_REGION }}`,
			[]string{"ATMOS_TEST_OVERLAY_REGION=euc1"},
		)
		require.NoError(t, err)
		assert.Equal(t, "deploy prod region=euc1", got)
	})

	t.Run("step env overlay does not leak into the shared executor env", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})

		_, err := resolveWorkflowStepCommand(capturedStepExecutor, `x={{ .env.ATMOS_TEST_LEAK_KEY }}`, []string{"ATMOS_TEST_LEAK_KEY=leaked"})
		require.NoError(t, err)

		_, present := capturedStepExecutor.Variables().Env["ATMOS_TEST_LEAK_KEY"]
		assert.False(t, present, "per-step env overlay leaked into the shared executor env")
	})

	t.Run("plain command without templates is unchanged", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		got, err := resolveWorkflowStepCommand(capturedStepExecutor, "terraform plan", nil)
		require.NoError(t, err)
		assert.Equal(t, "terraform plan", got)
	})

	t.Run("engine parity: Sprig/Gomplate functions resolve like custom commands", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		// Mirror the renderer alignment done in ExecuteWorkflow.
		capturedStepExecutor.Variables().SetTemplateRenderer(func(name, input string, data any) (string, error) {
			return ProcessTmpl(&schema.AtmosConfiguration{}, name, input, data, false)
		})
		capturedStepExecutor.Variables().Set("account", stepPkg.NewStepResult("prod"))

		got, err := resolveWorkflowStepCommand(capturedStepExecutor, `deploy {{ .steps.account.value | upper }}`, nil)
		require.NoError(t, err)
		assert.Equal(t, "deploy PROD", got)
	})

	t.Run("invalid template in command returns an error", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		_, err := resolveWorkflowStepCommand(capturedStepExecutor, `{{ .steps.invalid.value`, nil)
		require.Error(t, err)
	})
}

func TestResolveWorkflowStepEnvs(t *testing.T) {
	captureStepExecutor(t)

	t.Run("resolves .steps in workflow and step env values", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		capturedStepExecutor.Variables().Set("select", stepPkg.NewStepResult("vpc"))

		workflowEnv := map[string]string{"WF": "{{ .steps.select.value }}-wf"}
		stepEnv := map[string]string{"COMPONENT": "{{ .steps.select.value }}"}

		resolvedWorkflow, resolvedStep, err := resolveWorkflowStepEnvs(capturedStepExecutor, workflowEnv, stepEnv, nil)
		require.NoError(t, err)
		assert.Equal(t, "vpc-wf", resolvedWorkflow["WF"])
		assert.Equal(t, "vpc", resolvedStep["COMPONENT"])

		// Inputs are not mutated.
		assert.Equal(t, "{{ .steps.select.value }}", stepEnv["COMPONENT"])
	})

	t.Run("empty maps are returned unchanged", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		wf, step, err := resolveWorkflowStepEnvs(capturedStepExecutor, nil, nil, nil)
		require.NoError(t, err)
		assert.Empty(t, wf)
		assert.Empty(t, step)
	})

	t.Run("base env is available as {{ .env.* }} in env values", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		stepEnv := map[string]string{"DERIVED": "{{ .env.ATMOS_TEST_BASE }}-x"}

		_, resolvedStep, err := resolveWorkflowStepEnvs(capturedStepExecutor, nil, stepEnv, []string{"ATMOS_TEST_BASE=base"})
		require.NoError(t, err)
		assert.Equal(t, "base-x", resolvedStep["DERIVED"])
	})

	t.Run("env-step template value overrides the base fallback", func(t *testing.T) {
		capturedStepExecutor = newWorkflowStepExecutor(&schema.WorkflowDefinition{})
		capturedStepExecutor.Variables().SetTemplateEnv("ATMOS_TEST_BASE", "env-step")
		stepEnv := map[string]string{"DERIVED": "{{ .env.ATMOS_TEST_BASE }}-x"}

		_, resolvedStep, err := resolveWorkflowStepEnvs(capturedStepExecutor, nil, stepEnv, []string{"ATMOS_TEST_BASE=base"})
		require.NoError(t, err)
		assert.Equal(t, "env-step-x", resolvedStep["DERIVED"])
	})
}

// TestExecuteWorkflowKeepsLiteralStepFields verifies a workflow shell step written with !literal
// uses its command and env values exactly as written, while its other env values still render, and
// that the same command without the marker is rendered (and fails on the undefined function).
func TestExecuteWorkflowKeepsLiteralStepFields(t *testing.T) {
	if testing.Short() {
		t.Skipf("Skipping integration test in short mode: spawns actual shell process")
	}

	testDir := "../../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	out := filepath.Join(t.TempDir(), "out.txt")
	command := `printf %s "{{ y }}|$LIT|$TPL" > ` + filepath.ToSlash(out)

	t.Run("literal command and env value are kept", func(t *testing.T) {
		definition := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{{
			Name:          "write",
			Type:          "shell",
			Command:       command,
			Env:           map[string]string{"LIT": "{{ keep }}", "TPL": `{{ "rendered" }}`},
			LiteralFields: []string{"command", "env.LIT"},
		}}}
		require.NoError(t, ExecuteWorkflow(atmosConfig, "literal", "literal.yaml", definition, false, "", "", ""))

		got, err := os.ReadFile(out)
		require.NoError(t, err)
		assert.Equal(t, "{{ y }}|{{ keep }}|rendered", string(got))
	})

	t.Run("the same command without the marker is rendered and fails", func(t *testing.T) {
		definition := &schema.WorkflowDefinition{Steps: []schema.WorkflowStep{{
			Name: "write", Type: "shell", Command: command,
		}}}
		require.Error(t, ExecuteWorkflow(atmosConfig, "plain", "plain.yaml", definition, false, "", "", ""))
	})
}
