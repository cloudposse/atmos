package exec

import (
	"testing"

	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
)

// capturedStepExecutor is the step executor of the latest workflow run the test started (see
// captureStepExecutor), or one the test set itself for a helper that takes an executor.
var capturedStepExecutor *stepPkg.StepExecutor

// captureStepExecutor records each workflow run's step executor in capturedStepExecutor for the
// rest of the test, so the test can inspect the step results a run stored.
func captureStepExecutor(t *testing.T) {
	t.Helper()
	capturedStepExecutor = nil
	workflowStepExecutorCreated = func(executor *stepPkg.StepExecutor) { capturedStepExecutor = executor }
	t.Cleanup(func() {
		workflowStepExecutorCreated = nil
		capturedStepExecutor = nil
	})
}
