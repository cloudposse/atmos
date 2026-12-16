package errors

import "errors"

// Background process supervision errors.
var (
	// ErrBackgroundStopFailed identifies a background process that did not exit after it was stopped.
	ErrBackgroundStopFailed = errors.New("background process did not stop")
	// ErrBackgroundInvalid identifies a background process configuration that cannot be supervised.
	ErrBackgroundInvalid = errors.New("invalid background process")
)
