package component

import (
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

// Result is what an operation returns to the classifier.
// An exit-code type reads ExitCode. In-process types add more fields later.
type Result struct {
	// ExitCode is the raw exit code of the tool.
	ExitCode int
	// Err is a failure that has no exit code of its own, for example a failed lookup.
	Err error
}

// ExitCodeMapping maps raw exit codes to a state. It has the same shape for
// built-in types and for the user mapping of a custom type.
type ExitCodeMapping struct {
	// Codes maps an exit code to its state.
	Codes map[int]dtos.State
	// Default is the state of a code that Codes does not list. When empty, the state is failed.
	Default dtos.State
}

// Classify returns the state of exitCode. An unknown code uses Default.
// With no Default, the state is failed, so a surprise never reads as in sync.
func (m ExitCodeMapping) Classify(exitCode int) dtos.State {
	defer perf.Track(nil, "component.ExitCodeMapping.Classify")()

	if state, ok := m.Codes[exitCode]; ok {
		return state
	}
	if m.Default != "" {
		return m.Default
	}

	return dtos.StateFailed
}
