package schema

import (
	"fmt"
	"strings"
)

// backgroundStepTypes are the step types that can run with `background: true`.
var backgroundStepTypes = []string{containerStepType, TaskTypeShell}

// validateBackgroundStepType rejects `background: true` on a type that has no background runner.
func validateBackgroundStepType(step *WorkflowStep, index int, stepType string) error {
	for _, supported := range backgroundStepTypes {
		if stepType == supported {
			return nil
		}
	}
	return fmt.Errorf("%w: %s sets `background: true` but is type %q; background is supported for types %s",
		ErrWorkflowControlStepInvalid, workflowStepLabel(step, index), stepType, strings.Join(backgroundStepTypes, " and "))
}

// validateBackgroundShellStep rejects the fields a long-running background shell step cannot
// honor. `retry` and `expect` describe a command that finishes, and the output modes that wrap a
// finished command (viewport) cannot wrap one that keeps running. `timeout` bounds how long the
// step may take to become ready, so it requires `ready`; it never ends the process.
func validateBackgroundShellStep(step *WorkflowStep, index int) error {
	label := workflowStepLabel(step, index)
	var field string
	switch {
	case step.Retry != nil:
		field = "retry"
	case step.Expect != nil:
		field = "expect"
	case strings.TrimSpace(step.Output) == "viewport":
		field = "output: viewport"
	case step.Container.IsEnabled():
		field = "container"
	}
	if field != "" {
		return fmt.Errorf("%w: background shell %s cannot set `%s`; a background step keeps running until it is cancelled or the workflow ends (use `ready` to wait for its output)",
			ErrWorkflowControlStepInvalid, label, field)
	}
	if strings.TrimSpace(step.Timeout) != "" && step.Ready == nil {
		return fmt.Errorf("%w: background shell %s sets `timeout` without `ready`; on a background step `timeout` bounds how long it may take to become ready, and it never stops the process",
			ErrWorkflowControlStepInvalid, label)
	}
	return nil
}

// validateReadyPlacement rejects `ready` anywhere but on a `background: true` shell step,
// including the children of control steps, where it would otherwise be silently ignored.
func validateReadyPlacement(steps []WorkflowStep, parent string) error {
	for i := range steps {
		step := &steps[i]
		if step.Ready != nil && (!step.BackgroundAsync || effectiveWorkflowStepType(step.Type) != TaskTypeShell || parent != "") {
			return fmt.Errorf("%w: %s in %s sets `ready`, which applies only to a top-level shell step with `background: true`",
				ErrWorkflowControlStepInvalid, workflowStepLabel(step, i), workflowScope(parent))
		}
		if len(step.Steps) > 0 {
			if err := validateReadyPlacement(step.Steps, workflowStepName(step, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateBackgroundFreshness rejects `inputs` and `artifacts` on a background step. Freshness
// records success when the step launches, before it is ready, so a later run with unchanged
// inputs would skip the launch and leave no service for the readiness gate to wait for. The
// check runs before any step, so a record saved earlier cannot skip the step past it.
func validateBackgroundFreshness(step *WorkflowStep, index int) error {
	if step.Inputs == nil && step.Artifacts == nil {
		return nil
	}
	return fmt.Errorf("%w: background %s cannot declare `inputs` or `artifacts`; a background step must start on every run so later steps can wait for it",
		ErrWorkflowControlStepInvalid, workflowStepLabel(step, index))
}
