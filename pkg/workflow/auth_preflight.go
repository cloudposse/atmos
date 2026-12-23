package workflow

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
)

// AuthPreflight holds the workflow facts StepsNeedAuth uses to decide whether a step may run.
type AuthPreflight struct {
	Workflow            string
	Definition          *schema.WorkflowDefinition
	CommandLineStack    string
	CommandLineIdentity string
	Env                 map[string]string
}

// StepsNeedAuth reports whether any step that may run needs an identity, so the caller can
// create the auth manager once before the first step.
//
// The check runs before any step, so the run status is still success. A step whose condition
// references a freshness fact or the lifecycle status (success, failure, always, or the CEL
// `status` identifier) can't be decided yet: freshness facts are computed per step, and an
// earlier failure can make a failure handler run. Such a step counts as possibly runnable.
// Other steps are evaluated against the startup context.
func StepsNeedAuth(steps []schema.WorkflowStep, p AuthPreflight) (bool, error) {
	defer perf.Track(nil, "workflow.StepsNeedAuth")()

	for i := range steps {
		step := &steps[i]
		if err := schema.ValidateStepCondition(step.When); err != nil {
			return false, err
		}
		runs, err := stepMayRun(step, p)
		if err != nil {
			return false, err
		}
		if !runs {
			continue
		}
		if p.CommandLineIdentity != "" || strings.TrimSpace(step.Identity) != "" {
			return true, nil
		}
	}
	return false, nil
}

// stepMayRun reports whether step can run in this workflow, as far as the preflight can tell.
func stepMayRun(step *schema.WorkflowStep, p AuthPreflight) (bool, error) {
	declared := freshness.StepDeclarations{Inputs: step.Inputs, Artifacts: step.Artifacts, Preconditions: step.Preconditions}
	effective := freshness.EffectiveWhen(step.When, declared)
	if freshness.MentionsAnyFreshnessFact(effective) || step.When.MentionsLifecycleStatus() {
		return true, nil
	}
	return step.When.EvaluateWithImplicitSuccessE(BuildConditionContext(p.Workflow, p.Definition, step, p.CommandLineStack, p.Env))
}
