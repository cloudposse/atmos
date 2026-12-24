package workflow

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const customCommandStepTitle = "Unsupported custom command step"

// ValidateCustomCommandSteps rejects, before any step runs, the step fields that only workflows
// honor. Custom commands run every step in the foreground, so `background: true` would run a
// long-lived process to completion and `ready` would be ignored. It recurses into the children
// of control steps.
func ValidateCustomCommandSteps(commandName string, steps []schema.WorkflowStep) error {
	defer perf.Track(nil, "workflow.ValidateCustomCommandSteps")()

	for i := range steps {
		step := &steps[i]
		if field := unsupportedCustomCommandField(step); field != "" {
			return customCommandStepError(commandName, step, i, field)
		}
		if err := ValidateCustomCommandSteps(commandName, step.Steps); err != nil {
			return err
		}
	}
	return nil
}

// unsupportedCustomCommandField names the first workflow-only field step sets, or "".
func unsupportedCustomCommandField(step *schema.WorkflowStep) string {
	switch {
	case step.BackgroundAsync:
		return "background: true"
	case step.Ready != nil:
		return "ready"
	default:
		return ""
	}
}

func customCommandStepError(commandName string, step *schema.WorkflowStep, index int, field string) error {
	name := strings.TrimSpace(step.Name)
	if name == "" {
		name = fmt.Sprintf("#%d", index+1)
	}
	return errUtils.Build(errUtils.ErrCustomCommandStepUnsupported).
		WithTitle(customCommandStepTitle).
		WithExplanationf("Custom command `%s` step `%s` sets `%s`, but custom commands run every step in the foreground.", commandName, name, field).
		WithContext("command", commandName).
		WithContext("step", name).
		WithContext("field", field).
		WithHint("Background steps and `ready` are supported in workflows; move these steps into a workflow and run it from the command with an `atmos workflow` step").
		WithExitCode(1).
		Err()
}
