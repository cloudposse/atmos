package errors

import "errors"

// Step freshness (inputs/artifacts) errors.
var (
	// ErrFreshnessEnvResolve identifies an inputs.sources or artifacts.paths pattern that reads a
	// step environment value that is unresolved while the patterns are prepared, so freshness
	// cannot be computed.
	ErrFreshnessEnvResolve = errors.New("failed to resolve the step environment for inputs and artifacts")
	// ErrFreshnessEnvDeferred identifies a step environment value that only exists once the step
	// runs, such as a value produced by valueCommand.
	ErrFreshnessEnvDeferred = errors.New("the value is produced when the step runs")
)
