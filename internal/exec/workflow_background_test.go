package exec

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
)

// backgroundServeStep is a background shell step that runs the test binary as a service printing
// "ready" and then sleeping for a minute, with its PID written to pidFile.
func backgroundServeStep(t *testing.T, name, pidFile string) schema.WorkflowStep {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	return schema.WorkflowStep{
		Name:            name,
		Type:            schema.TaskTypeShell,
		BackgroundAsync: true,
		Command:         fmt.Sprintf("'%s'", filepath.ToSlash(exe)),
		Env:             map[string]string{testEnvBackgroundServe: "1", testEnvPIDFile: pidFile},
		Ready:           &schema.StepReady{Stdout: []string{"^ready$"}},
	}
}

func backgroundWorkflowConfig(t *testing.T) schema.AtmosConfiguration {
	t.Helper()
	stacksPath := "../../tests/fixtures/scenarios/workflows"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)
	return atmosConfig
}

// assertProcessGone fails when the process recorded in pidFile is still alive. Windows cannot
// probe a process without signalling it, so there the prompt return of the workflow is the proof.
func assertProcessGone(t *testing.T, pidFile string) {
	t.Helper()
	content, err := os.ReadFile(pidFile)
	require.NoError(t, err, "the background service never started")
	pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
	require.NoError(t, err)
	if runtime.GOOS == "windows" {
		return
	}
	proc, err := os.FindProcess(pid)
	require.NoError(t, err)
	assert.Error(t, proc.Signal(syscall.Signal(0)), "background service %d is still running after the workflow ended", pid)
}

func TestExecuteWorkflow_BackgroundShellStepLifecycle(t *testing.T) {
	atmosConfig := backgroundWorkflowConfig(t)
	pidFile := filepath.Join(t.TempDir(), "svc.pid")
	marker := filepath.Join(t.TempDir(), "foreground.txt")
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			backgroundServeStep(t, "svc", pidFile),
			{Name: "wait-svc", Type: schema.TaskTypeWait, For: []string{"svc"}},
			{Name: "use-svc", Type: schema.TaskTypeShell, Command: fmt.Sprintf("echo used > '%s'", filepath.ToSlash(marker))},
		},
	}

	started := time.Now()
	err := ExecuteWorkflow(atmosConfig, "test-background-shell", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err)
	// The service sleeps for a minute; the workflow ends promptly because its teardown terminates
	// the service's process group and waits for it to exit.
	assert.Less(t, time.Since(started), 30*time.Second)
	content, err := os.ReadFile(marker)
	require.NoError(t, err, "the foreground step after the wait did not run")
	assert.Equal(t, "used\n", string(content))
	assertProcessGone(t, pidFile)
}

func TestExecuteWorkflow_BackgroundShellStepImplicitGateAndCancel(t *testing.T) {
	atmosConfig := backgroundWorkflowConfig(t)
	pidFile := filepath.Join(t.TempDir(), "svc.pid")
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			backgroundServeStep(t, "svc", pidFile),
			// No explicit wait: the implicit readiness gate runs before this foreground step.
			{Name: "after", Type: schema.TaskTypeShell, Command: "echo after"},
			{Name: "stop-svc", Type: schema.TaskTypeCancel, For: []string{"svc"}},
		},
	}
	err := ExecuteWorkflow(atmosConfig, "test-background-shell-cancel", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.NoError(t, err)
	assertProcessGone(t, pidFile)
}

func TestExecuteWorkflow_BackgroundShellStepExitsBeforeReady(t *testing.T) {
	atmosConfig := backgroundWorkflowConfig(t)
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{
				Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true,
				Command: "echo bind failed; exit 4",
				Ready:   &schema.StepReady{Output: []string{"listening"}},
			},
			{Name: "wait-svc", Type: schema.TaskTypeWait, For: []string{"svc"}},
		},
	}
	err := ExecuteWorkflow(atmosConfig, "test-background-shell-exit", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.ErrorIs(t, err, errUtils.ErrBackgroundExited)
}

func TestExecuteWorkflow_BackgroundShellStepValidation(t *testing.T) {
	atmosConfig := backgroundWorkflowConfig(t)
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{Name: "build", Type: schema.TaskTypeShell, Command: "echo build", Ready: &schema.StepReady{Output: []string{"done"}}},
		},
	}
	err := ExecuteWorkflow(atmosConfig, "test-background-shell-invalid", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
	require.ErrorIs(t, err, schema.ErrWorkflowControlStepInvalid)
}

func TestExecuteWorkflow_DryRunBackgroundShellStep(t *testing.T) {
	atmosConfig := backgroundWorkflowConfig(t)
	workflowDef := &schema.WorkflowDefinition{
		Steps: []schema.WorkflowStep{
			{Name: "svc", Type: schema.TaskTypeShell, BackgroundAsync: true, Command: "exit 9", Ready: &schema.StepReady{Output: []string{"never"}}},
			{Name: "wait-svc", Type: schema.TaskTypeWait, For: []string{"svc"}},
		},
	}
	require.NoError(t, ExecuteWorkflow(atmosConfig, "test-background-shell-dry-run", "/path/to/workflow.yaml", workflowDef, true, "", "", ""))
}

// TestExecuteWorkflow_ReadinessGateCountsAgainstStepTimeout verifies that the implicit readiness
// gate before a foreground step that declares artifacts ends at that step's own `timeout:`, rather
// than waiting for a background service that never becomes ready.
func TestExecuteWorkflow_ReadinessGateCountsAgainstStepTimeout(t *testing.T) {
	tests := []struct {
		name      string
		artifacts *schema.Artifacts
	}{
		{name: "step with artifacts", artifacts: &schema.Artifacts{Paths: []string{"build.txt"}}},
		// A step with no inputs or artifacts records no freshness state; its timeout still starts
		// before the gate.
		{name: "step without freshness declarations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(freshness.ArtifactLocksEnv, "")
			atmosConfig := backgroundWorkflowConfig(t)
			tmpDir := t.TempDir()
			atmosConfig.BasePath = tmpDir
			pidFile := filepath.Join(tmpDir, "svc.pid")
			marker := filepath.Join(tmpDir, "build.txt")
			svc := backgroundServeStep(t, "svc", pidFile)
			// The service prints "ready" but the gate waits for a line it never prints.
			svc.Ready = &schema.StepReady{Stdout: []string{"^never$"}}
			workflowDef := &schema.WorkflowDefinition{
				Steps: []schema.WorkflowStep{
					svc,
					{
						// The timeout leaves the service time to start and record its PID even under the race
						// detector, so the teardown assertion below observes a process that actually ran. It
						// stays far below the service's own one-minute lifetime and the 30-second bound.
						Name: "build", Type: schema.TaskTypeShell, WorkingDirectory: tmpDir, Timeout: "5s",
						Command:   fmt.Sprintf("echo built > '%s'", filepath.ToSlash(marker)),
						Artifacts: tt.artifacts,
					},
				},
			}

			started := time.Now()
			err := ExecuteWorkflow(atmosConfig, "test-readiness-gate-timeout", "/path/to/workflow.yaml", workflowDef, false, "", "", "")
			require.ErrorIs(t, err, errUtils.ErrStepTimeout, "the gate ends at the step's timeout")
			assert.Less(t, time.Since(started), 30*time.Second, "the step does not wait for the service's own readiness limit")
			assert.NoFileExists(t, marker, "the step's command does not run after its gate fails")
			assertProcessGone(t, pidFile)
		})
	}
}
