package workflow

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
)

// AuthNeed says whether a workflow needs the auth manager, and how sure the preflight is.
type AuthNeed int

const (
	// AuthNotNeeded means no step that can run declares an identity.
	AuthNotNeeded AuthNeed = iota
	// AuthNeededAfterFailure means only steps that run after an earlier failure (failure
	// handlers) declare an identity. A successful run never uses the auth manager.
	AuthNeededAfterFailure
	// AuthNeededByNestedStep means only nested children of steps on the success path (parallel or
	// matrix steps) declare an identity. A child that cannot get its credentials fails inside its
	// group, which may be best-effort, so the workflow does not need the manager to start.
	AuthNeededByNestedStep
	// AuthNeeded means a step that runs on the success path declares an identity itself, or the
	// command line selects one.
	AuthNeeded
)

// SharesAuthWithComponentLookups reports whether component lookups (script and component-info
// resolvers) use the workflow's auth manager. When a step on the success path or the command line
// selects an identity, every step shares the manager, as before. When only nested children or
// failure handlers select identities, the manager exists only to prepare their credentials:
// component lookups get none, as when no manager was created for such workflows, so a lookup never
// uses an auth context another step authenticated and each component's own auth configuration
// applies.
func (n AuthNeed) SharesAuthWithComponentLookups() bool {
	return n == AuthNeeded
}

// AuthPreflight holds the workflow facts StepsNeedAuth uses to decide whether a step may run.
type AuthPreflight struct {
	Workflow            string
	Definition          *schema.WorkflowDefinition
	CommandLineStack    string
	CommandLineIdentity string
	Env                 map[string]string
}

// StepsNeedAuth reports whether the steps need the auth manager, so the caller can create it once
// before the first step.
//
// The check runs before any step, so the run status is still success. Every top-level condition is
// evaluated against that startup context, so a condition error stops the workflow before any work
// runs. Freshness facts are computed per step, so they are treated as unknown: a step counts as
// running when its condition can still be true. A step that does not run at startup but whose
// condition references the lifecycle status (success, failure, always, or the CEL `status`
// identifier) may still run after an earlier failure, so its identity yields
// AuthNeededAfterFailure. An identity only on a nested child of a step on the success path yields
// AuthNeededByNestedStep. The strongest need across all steps wins.
func StepsNeedAuth(steps []schema.WorkflowStep, p AuthPreflight) (AuthNeed, error) {
	defer perf.Track(nil, "workflow.StepsNeedAuth")()

	need := AuthNotNeeded
	for i := range steps {
		step := &steps[i]
		if err := schema.ValidateStepCondition(step.When); err != nil {
			return AuthNotNeeded, err
		}
		stepNeed, err := stepRunNeed(step, p)
		if err != nil {
			return AuthNotNeeded, err
		}
		if identityNeed := stepIdentityNeed(step, stepNeed, p.CommandLineIdentity); identityNeed > need {
			need = identityNeed
		}
	}
	return need, nil
}

// stepRunNeed reports whether step runs on the success path (AuthNeeded), only after a failure
// (AuthNeededAfterFailure), or not at all (AuthNotNeeded), as far as the preflight can tell.
func stepRunNeed(step *schema.WorkflowStep, p AuthPreflight) (AuthNeed, error) {
	ctx := BuildConditionContext(p.Workflow, p.Definition, step, p.CommandLineStack, p.Env)
	declared := freshness.StepDeclarations{Inputs: step.Inputs, Artifacts: step.Artifacts, Preconditions: step.Preconditions}
	effective := freshness.EffectiveWhen(step.When, declared)
	var runs bool
	var err error
	if freshness.MentionsAnyFreshnessFact(effective) {
		runs, err = freshness.MayRunBeforeFacts(effective, &ctx)
	} else {
		runs, err = step.When.EvaluateWithImplicitSuccessE(ctx)
	}
	if err != nil {
		return AuthNotNeeded, err
	}
	switch {
	case runs:
		return AuthNeeded, nil
	case step.When.MentionsLifecycleStatus():
		return AuthNeededAfterFailure, nil
	default:
		return AuthNotNeeded, nil
	}
}

// stepIdentityNeed returns the auth need of step, which runs as runNeed says: runNeed when the
// command line or the step itself selects an identity, at most AuthNeededByNestedStep when only a
// nested child (parallel or matrix steps) declares one, and AuthNotNeeded otherwise. Child
// conditions are not evaluated: the runtime decides them in the parent's context, after the parent
// runs.
func stepIdentityNeed(step *schema.WorkflowStep, runNeed AuthNeed, commandLineIdentity string) AuthNeed {
	switch {
	case commandLineIdentity != "" || strings.TrimSpace(step.Identity) != "":
		return runNeed
	case hasNestedIdentity(step.Steps):
		return min(runNeed, AuthNeededByNestedStep)
	default:
		return AuthNotNeeded
	}
}

// hasNestedIdentity reports whether any step in steps, or below them, declares an identity that
// its executor uses.
func hasNestedIdentity(steps []schema.WorkflowStep) bool {
	for i := range steps {
		if (controlChildUsesIdentity(&steps[i]) && strings.TrimSpace(steps[i].Identity) != "") || hasNestedIdentity(steps[i].Steps) {
			return true
		}
	}
	return false
}

// controlChildUsesIdentity reports whether a nested child of a parallel or matrix step runs with
// its identity's credentials. ControlCommandExecutor.Execute prepares credentials for shell, atmos
// (the default type) and script children; a sleep child never uses them.
func controlChildUsesIdentity(step *schema.WorkflowStep) bool {
	switch strings.TrimSpace(step.Type) {
	case "", schema.TaskTypeShell, schema.TaskTypeAtmos, schema.TaskTypeScript:
		return true
	default:
		return false
	}
}
