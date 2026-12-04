package errors

import "errors"

// Errors for applying `expect:` to command steps.
var (
	// ErrExpectRequiresCapturedOutput identifies `expect` command criteria on a step that captures no output.
	ErrExpectRequiresCapturedOutput = errors.New("expect requires captured output")
)
