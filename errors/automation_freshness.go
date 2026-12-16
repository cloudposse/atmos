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
	// ErrFreshnessArtifactMissing identifies an artifacts.paths match that no longer exists when its
	// content is hashed, such as a link whose target was removed.
	ErrFreshnessArtifactMissing = errors.New("artifact matched by artifacts.paths no longer exists")
	// ErrFreshnessArtifactInspect identifies an artifacts.paths match whose file could not be
	// inspected, for example because permission was denied.
	ErrFreshnessArtifactInspect = errors.New("failed to inspect an artifact matched by artifacts.paths")
	// ErrFreshnessArtifactLock identifies an artifacts.paths lock that could not be taken, so the
	// step cannot run without risking a record of another run's output.
	ErrFreshnessArtifactLock = errors.New("failed to lock the artifacts declared by artifacts.paths")
	// ErrFreshnessArtifactLockOrder identifies a nested run that would wait for an artifacts.paths
	// lock out of order with the locks its parent runs hold, which could block both runs.
	ErrFreshnessArtifactLockOrder = errors.New("artifact lock would be taken out of order with the locks the parent run holds")
)
