package step

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/api"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

const maxAutomationDepth = 64

// AutomationLibrary exposes the existing registry to Go callers and embedded languages.
// State is owned by an invocation; Fork snapshots it for a parallel task.
type AutomationLibrary struct {
	vars           *Variables
	workflow       *schema.WorkflowDefinition
	processChanges map[string]string
}

// NewAutomationLibrary snapshots the caller's context without letting a script
// mutate its enclosing workflow, command, or hook variables.
func NewAutomationLibrary(vars *Variables, workflow *schema.WorkflowDefinition) *AutomationLibrary {
	defer perf.Track(nil, "step.NewAutomationLibrary")()
	if vars == nil {
		vars = NewVariables()
	}
	snapshot := vars.Clone()
	snapshot.artifactSession()
	snapshot.automationDepth++
	return &AutomationLibrary{vars: snapshot, workflow: workflow, processChanges: map[string]string{}}
}

// Names includes canonical names and aliases from the live registry.
func (l *AutomationLibrary) Names() []string {
	defer perf.Track(nil, "step.AutomationLibrary.Names")()
	names := []string{}
	for name, handler := range List() {
		names = append(names, name)
		if aliases, ok := handler.(aliasedHandler); ok {
			names = append(names, aliases.GetAliases()...)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Fork isolates mutable variables for an invocation or concurrent task.
func (l *AutomationLibrary) Fork() api.StepLibrary {
	defer perf.Track(nil, "step.AutomationLibrary.Fork")()
	return &AutomationLibrary{vars: l.vars.Clone(), workflow: l.workflow, processChanges: maps.Clone(l.processChanges)}
}

// ForkTask isolates artifact operation identities while retaining the report collector and schedule.
func (l *AutomationLibrary) ForkTask() api.StepLibrary {
	defer perf.Track(nil, "step.AutomationLibrary.ForkTask")()
	fork := l.Fork().(*AutomationLibrary)
	parent := l.vars.artifactSession()
	parent.mu.Lock()
	collector := parent.collector
	parent.mu.Unlock()
	fork.vars.artifacts = newArtifactSession()
	fork.vars.artifacts.collector = collector
	return fork
}

var (
	_ api.GroupScheduler  = (*AutomationLibrary)(nil)
	_ api.ScheduledForker = (*automationGroup)(nil)
)

// ScheduleGroup reserves the scheduled position of a parallel group and returns the library its
// branches fork from, so artifact reports order the branches by where they were scheduled. It
// implements api.GroupScheduler.
func (l *AutomationLibrary) ScheduleGroup() api.ScheduledForker {
	defer perf.Track(nil, "step.AutomationLibrary.ScheduleGroup")()
	return &automationGroup{AutomationLibrary: l, group: l.vars.ScheduleGroup()}
}

// automationGroup is the library of one parallel group: it forks every branch at the group's
// reserved position.
type automationGroup struct {
	*AutomationLibrary
	group *ScheduledGroup
}

// ForkAt isolates a parallel branch like Fork and records the branch's scheduled index. It
// implements api.ScheduledForker.
func (g *automationGroup) ForkAt(index int) api.StepLibrary {
	defer perf.Track(nil, "step.automationGroup.ForkAt")()
	return &AutomationLibrary{vars: g.group.ForkAt(index), workflow: g.workflow, processChanges: maps.Clone(g.processChanges)}
}

// Run validates configuration and dispatches through the shared step executor.
func (l *AutomationLibrary) Run(ctx context.Context, call *api.StepCall) (*api.StepResult, error) {
	defer perf.Track(nil, "step.AutomationLibrary.Run")()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.vars.automationDepth > maxAutomationDepth {
		return nil, fmt.Errorf("%w: automation step nesting exceeds 64 levels", errUtils.ErrAutomation)
	}
	step, err := decodeAutomationStep(call)
	if err != nil {
		return nil, err
	}
	result, err := l.runStep(ctx, step, call)
	return result, withCaptureHint(step, err)
}

func (l *AutomationLibrary) runStep(ctx context.Context, step *schema.WorkflowStep, call *api.StepCall) (*api.StepResult, error) {
	if err := validateAutomationStep(step, call.Parallel || l.vars.automationParallel); err != nil {
		return nil, err
	}
	if err := l.prepareCall(step, call); err != nil {
		return nil, err
	}
	deadline, err := l.automationDeadline(ctx, step)
	if err != nil {
		return nil, err
	}
	defer deadline.Stop()
	ctx = deadline.Context()
	if call.SpinnerActive && call.Type == "spin" {
		ctx = WithOutputSuppressed(ctx)
	}
	before := maps.Clone(l.vars.Env)
	result, err := l.execute(ctx, step)
	l.rememberEnvironment(before)
	if err == nil {
		// A handler may report success after its background work was canceled by its own deadline.
		// Parent cancellation must not turn a successful handler into an error.
		if timeoutErr := deadline.Expired(); errors.Is(timeoutErr, errUtils.ErrStepTimeout) {
			err = timeoutErr
		}
	}

	if err != nil {
		// Some handlers return only the process exit code after cancellation (notably
		// Windows shell commands). Keep the owning context's cause reachable as well, and report
		// the step's own timeout as ErrStepTimeout instead of a bare "context deadline exceeded".
		if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
			err = errors.Join(ctxErr, err)
		}
		return nil, deadline.Wrap(err)
	}
	if result == nil {
		return &api.StepResult{}, nil
	}
	return &api.StepResult{
		Value: result.Value, Values: slices.Clone(result.Values), Metadata: maps.Clone(result.Metadata),
		Outputs: maps.Clone(result.Outputs), Skipped: result.Skipped, Error: result.Error,
	}, nil
}

func (l *AutomationLibrary) execute(ctx context.Context, step *schema.WorkflowStep) (*StepResult, error) {
	executor := NewStepExecutorWithVars(l.vars)
	executor.SetWorkflow(l.workflow)
	var result *StepResult
	retryConfig := step.Retry
	handler, _ := Get(step.Type)
	if handler.GetName() == "http" {
		// The http handler owns its retry policy, including how retry.conditions classify a response.
		retryConfig = nil
	}
	// retry.conditions limit which failures are retried, for every step type.
	shouldRetry, err := RetryPredicate(retryConfig)
	if err != nil {
		return nil, err
	}
	err = retry.WithPredicate(ctx, retryConfig, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var runErr error
		result, runErr = executor.Execute(ctx, step)
		return runErr
	}, shouldRetry)
	return result, err
}

func (l *AutomationLibrary) rememberEnvironment(before map[string]string) {
	for key, value := range l.vars.Env {
		if previous, exists := before[key]; !exists || previous != value {
			l.processChanges[key] = value
		}
	}
}

func (l *AutomationLibrary) prepareCall(step *schema.WorkflowStep, call *api.StepCall) error {
	if call.ProcessEnv != nil {
		l.vars.Env = envpkg.SliceToMap(call.ProcessEnv)
	}
	if l.vars.Env == nil {
		l.vars.Env = map[string]string{}
	}
	maps.Copy(l.vars.Env, l.processChanges)
	l.vars.automationParallel = call.Parallel || l.vars.automationParallel
	l.vars.OutputWriters = OutputWriters{Stdout: call.Stdout, Stderr: call.Stderr}
	dir, err := l.vars.Resolve(step.WorkingDirectory)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = call.WorkingDirectory
	} else if !filepath.IsAbs(dir) {
		dir = filepath.Join(call.WorkingDirectory, dir)
	}
	step.WorkingDirectory = dir
	return nil
}

func decodeAutomationStep(call *api.StepCall) (*schema.WorkflowStep, error) {
	if call == nil {
		return nil, fmt.Errorf("%w: step request is required", errUtils.ErrAutomation)
	}
	fields := call.Configuration
	if fields == nil {
		fields = map[string]any{}
	}
	var node yaml.Node
	if err := node.Encode(fields); err != nil {
		return nil, fmt.Errorf("%w: step configuration: %w", errUtils.ErrAutomation, err)
	}
	if err := validateAutomationStepFields(&node, call.Type); err != nil {
		return nil, err
	}
	mapping := &node
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "type"}, &yaml.Node{Kind: yaml.ScalarNode, Value: call.Type})
	var step schema.WorkflowStep
	// Decode through the YAML schema so polymorphic with/output/background fields
	// retain exactly the same meaning as they have in workflow files.
	if err := node.Decode(&step); err != nil {
		return nil, fmt.Errorf("%w: step configuration: %w", errUtils.ErrAutomation, err)
	}
	step.Type = call.Type
	if step.Name == "" {
		step.Name = call.Type
	}
	return &step, nil
}

// Validate checks a Go request without executing a handler or mutating state.
func (l *AutomationLibrary) Validate(call *api.StepCall) error {
	defer perf.Track(nil, "step.AutomationLibrary.Validate")()
	step, err := decodeAutomationStep(call)
	if err != nil {
		return err
	}
	return withCaptureHint(step, validateAutomationStep(step, call.Parallel || l.vars.automationParallel))
}
