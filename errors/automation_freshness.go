package errors

import "errors"

// Step freshness (inputs/artifacts) errors.
var (
	// ErrFreshnessEnvResolve identifies a step environment value that failed to render while the
	// step's inputs.sources and artifacts.paths were prepared, so freshness cannot be computed.
	ErrFreshnessEnvResolve = errors.New("failed to resolve the step environment for inputs and artifacts")
)
