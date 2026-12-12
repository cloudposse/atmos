package exec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
	"github.com/cloudposse/atmos/pkg/schema"
	workflowPkg "github.com/cloudposse/atmos/pkg/workflow"
)

// workflowCommandSupportsTemplating reports whether a workflow step type carries
// a raw command that is executed inline (outside the step-handler registry) and
// therefore must be resolved through the step variables before it runs. Handler
// step types such as input, choose, container, and toast resolve their own
// fields via the executor, so they are excluded here.
func workflowCommandSupportsTemplating(commandType string) bool {
	switch commandType {
	case "shell", "atmos", schema.TaskTypeExec:
		return true
	default:
		return false
	}
}

// resolveWorkflowStepCommand resolves step-variable templates
// ({{ .steps.* }}, {{ .env.* }}, {{ .flags.* }}, plus Sprig/Gomplate functions)
// in an inline workflow command using results captured by earlier steps. This
// gives workflow shell/atmos/exec steps the same access to prior step outputs
// that custom command steps already have.
//
// The step environment is overlaid as {{ .env.* }} for this call only (it does
// not mutate the shared executor's env), so per-step env does not leak across
// steps. It is a no-op when the shared step executor has not been initialized.
func resolveWorkflowStepCommand(command string, stepEnv []string) (string, error) {
	defer perf.Track(nil, "exec.resolveWorkflowStepCommand")()

	if command == "" || stepExecutorState == nil {
		return command, nil
	}
	return stepExecutorState.Variables().ResolveWith(command, envpkg.SliceToMap(stepEnv))
}

// resolveWorkflowStepEnvs resolves step-variable templates in both the
// workflow-level and step-level `env:` maps against the base environment, so the
// caller can perform a single error check before merging them.
func resolveWorkflowStepEnvs(workflowEnv, stepEnv map[string]string, baseEnv []string) (map[string]string, map[string]string, error) {
	defer perf.Track(nil, "exec.resolveWorkflowStepEnvs")()

	resolvedWorkflowEnv, err := resolveWorkflowStepEnv(workflowEnv, baseEnv)
	if err != nil {
		return nil, nil, err
	}
	resolvedStepEnv, err := resolveWorkflowStepEnv(stepEnv, baseEnv)
	if err != nil {
		return nil, nil, err
	}
	return resolvedWorkflowEnv, resolvedStepEnv, nil
}

// resolveWorkflowStepEnv resolves step-variable templates in the values of a
// workflow/step `env:` map, using prior step results and the base environment.
// This mirrors how custom command steps resolve their `env:` (ResolveEnvMap), so
// a value such as `COMPONENT: "{{ .steps.select.value }}"` is populated before
// it reaches the subprocess. Returns the input unchanged when there is nothing
// to resolve or the shared executor is not initialized.
func resolveWorkflowStepEnv(envMap map[string]string, baseEnv []string) (map[string]string, error) {
	defer perf.Track(nil, "exec.resolveWorkflowStepEnv")()

	if len(envMap) == 0 || stepExecutorState == nil {
		return envMap, nil
	}
	overlay := envpkg.SliceToMap(baseEnv)
	vars := stepExecutorState.Variables()
	resolved := make(map[string]string, len(envMap))
	for key, value := range envMap {
		rendered, err := vars.ResolveWithFallback(value, overlay)
		if err != nil {
			return nil, err
		}
		resolved[key] = rendered
	}
	return resolved, nil
}

// workflowFreshnessEnvParams groups the environment layers and the effective stack a workflow
// step's command renders with.
type workflowFreshnessEnvParams struct {
	workflowEnv   map[string]string
	persistentEnv map[string]string
	baseEnv       []string
	// stack is the step's effective stack (command line, then step `stack:`, then workflow
	// `stack:`), exposed as {{ .flags.stack }}.
	stack string
}

// resolveWorkflowStepStack returns a workflow step's effective stack. The workflow `stack`
// attribute overrides the stack in the `command` (if specified), the step `stack` attribute
// overrides the workflow `stack` attribute, and the stack defined on the command line has the
// highest priority.
func resolveWorkflowStepStack(workflowDefinition *schema.WorkflowDefinition, step *schema.WorkflowStep, commandLineStack string) string {
	finalStack := ""
	if workflowStack := strings.TrimSpace(workflowDefinition.Stack); workflowStack != "" {
		finalStack = workflowStack
	}
	if stepStack := strings.TrimSpace(step.Stack); stepStack != "" {
		finalStack = stepStack
	}
	if commandLineStack != "" {
		finalStack = commandLineStack
	}
	return finalStack
}

// renderWorkflowFreshnessDeclarations renders the inputs.sources and artifacts.paths of a workflow
// step with the variables its command renders with (see resolveWorkflowStepCommand): prior step
// results, flags with the step's own effective stack as {{ .flags.stack }}, and the step
// environment (base, workflow, env-step, and step `env:` layers) as {{ .env.* }}. The environment
// is assembled the same way the step's command sees it, minus identity credentials, which are
// only fetched for steps that run. An env layer that fails to render returns an error wrapping
// ErrFreshnessEnvResolve, so the step fails instead of computing freshness from a partial
// environment.
func renderWorkflowFreshnessDeclarations(step *schema.WorkflowStep, params workflowFreshnessEnvParams, declared freshness.StepDeclarations) (freshness.StepDeclarations, error) {
	defer perf.Track(nil, "exec.renderWorkflowFreshnessDeclarations")()

	if stepExecutorState == nil {
		return freshness.PatternRenderer{StepName: step.Name}.Apply(declared)
	}
	env, err := workflowFreshnessEnv(step, params)
	if err != nil {
		return freshness.StepDeclarations{}, err
	}
	// Render on a copy so the step's stack never leaks into the shared executor before the step
	// runs, and a stale stack from an earlier step never reaches this step's patterns.
	vars := stepExecutorState.Variables().Clone()
	vars.SetFlag("stack", params.stack)
	return vars.FreshnessPatternRenderer(step.Name, envpkg.SliceToMap(env)).Apply(declared)
}

// renderWorkflowStepFreshness renders a workflow step's freshness declarations and sorts a failure
// by its effect: an environment that fails to resolve is a step error (the step fails and the
// workflow continues with failure status), and any other render failure is fatal to the workflow.
func renderWorkflowStepFreshness(step *schema.WorkflowStep, params workflowFreshnessEnvParams, declared freshness.StepDeclarations) (rendered freshness.StepDeclarations, stepErr, fatalErr error) {
	rendered, err := renderWorkflowFreshnessDeclarations(step, params, declared)
	switch {
	case err == nil:
		return rendered, nil, nil
	case errors.Is(err, errUtils.ErrFreshnessEnvResolve):
		return freshness.StepDeclarations{}, err, nil
	default:
		return freshness.StepDeclarations{}, nil, err
	}
}

// workflowFreshnessEnv assembles the environment a workflow step's command renders with, for
// rendering its freshness patterns. Any layer that fails to resolve is returned as an error.
func workflowFreshnessEnv(step *schema.WorkflowStep, params workflowFreshnessEnvParams) ([]string, error) {
	renderStepEnv, literalStepEnv := step.SplitLiteralEnv(step.Env)
	workflowEnv, stepEnv, err := resolveWorkflowStepEnvs(params.workflowEnv, renderStepEnv, params.baseEnv)
	if err != nil {
		return nil, fmt.Errorf("%w: step %q: %w", errUtils.ErrFreshnessEnvResolve, step.Name, err)
	}
	if len(literalStepEnv) > 0 {
		if stepEnv == nil {
			stepEnv = make(map[string]string, len(literalStepEnv))
		}
		maps.Copy(stepEnv, literalStepEnv)
	}
	env, err := prepareStepEnvironment(params.baseEnv, "", step.Name, nil, workflowEnv, params.persistentEnv, stepEnv)
	if err != nil {
		return nil, fmt.Errorf("%w: step %q: %w", errUtils.ErrFreshnessEnvResolve, step.Name, err)
	}
	return env, nil
}

// computeWorkflowStepFacts renders the step's `artifacts.images` into declared, resolves the registry
// environment the step runs with (opts), and computes the step's freshness facts against id.
func computeWorkflowStepFacts(checker *freshness.Checker, declared *freshness.StepDeclarations, id freshness.StepIdentity, opts *workflowPkg.StepFreshnessOptions) (freshness.Facts, error) {
	defer perf.Track(nil, "exec.computeWorkflowStepFacts")()

	artifacts, env, err := workflowPkg.PrepareStepFreshness(context.Background(), declared.Artifacts, opts)
	if err != nil {
		return freshness.Facts{}, err
	}
	declared.Artifacts = artifacts
	id.Env = env
	return checker.Compute(opts.When, *declared, id)
}
