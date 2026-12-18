package background

import (
	"context"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Dispatcher is a Runner that starts each step with the Runner registered for the step's type,
// so a workflow supervises container services and processes through one registry.
type Dispatcher struct {
	runners map[string]Runner
}

var _ Runner = (*Dispatcher)(nil)

// NewDispatcher returns a Dispatcher over runners, keyed by step type (for example "container"
// or "shell").
func NewDispatcher(runners map[string]Runner) *Dispatcher {
	defer perf.Track(nil, "background.NewDispatcher")()

	copied := make(map[string]Runner, len(runners))
	for stepType, runner := range runners {
		copied[stepType] = runner
	}
	return &Dispatcher{runners: copied}
}

// Start starts step with the Runner registered for its type. A type without a Runner fails with
// errUtils.ErrBackgroundInvalid.
func (d *Dispatcher) Start(ctx context.Context, step *schema.WorkflowStep, env []string) (Handle, error) {
	defer perf.Track(nil, "background.Dispatcher.Start")()

	stepType := strings.TrimSpace(step.Type)
	runner, ok := d.runners[stepType]
	if !ok {
		return nil, errUtils.Build(errUtils.ErrBackgroundInvalid).
			WithExplanationf("Step `%s` sets `background: true`, but type %q cannot run in the background.", step.Name, stepType).
			WithContext("step", step.Name).
			WithContext("type", stepType).
			WithHintf("Background steps support these types: %s", strings.Join(d.types(), ", ")).
			Err()
	}
	return runner.Start(ctx, step, env)
}

// types lists the registered step types in sorted order.
func (d *Dispatcher) types() []string {
	types := make([]string, 0, len(d.runners))
	for stepType := range d.runners {
		types = append(types, stepType)
	}
	sort.Strings(types)
	return types
}
