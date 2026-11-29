package errors

import "errors"

// Errors for the Atmos Automation Language process, filesystem, and expectation builtins, and for
// the shared `expect:` and background-process supervision they build on.
var (
	// ErrExpectInvalidPattern identifies an `expect` pattern that is not a valid regular expression.
	ErrExpectInvalidPattern = errors.New("invalid expect pattern")
	// ErrExpectFieldUnsupported identifies an `expect` field that the step or builtin does not support.
	ErrExpectFieldUnsupported = errors.New("unsupported expect field")
	// ErrExpectationNotMet identifies a command whose output did not satisfy its `expect` criteria.
	ErrExpectationNotMet = errors.New("command output did not match expect")

	// ErrProcessFileInvalid identifies a stdout_file or stdin_file that cannot be used.
	ErrProcessFileInvalid = errors.New("invalid process file")
	// ErrPipelineStageFailed identifies an exec.pipeline stage that exited with a non-zero code.
	ErrPipelineStageFailed = errors.New("pipeline stage failed")

	// ErrFileDigestFailed identifies a file that could not be hashed.
	ErrFileDigestFailed = errors.New("cannot compute file digest")
	// ErrFileDigestAlgorithm identifies an unsupported digest algorithm.
	ErrFileDigestAlgorithm = errors.New("unsupported digest algorithm")
	// ErrChecksumInvalid identifies a checksum that is not written as <algorithm>:<hex>.
	ErrChecksumInvalid = errors.New("invalid checksum")
	// ErrFileLockHeld identifies an fs.lock path that another holder already locks.
	ErrFileLockHeld = errors.New("file is locked by another holder")
	// ErrFileLockFailed identifies an fs.lock acquisition that failed for a reason other than contention.
	ErrFileLockFailed = errors.New("cannot acquire file lock")
	// ErrFileLockSymlinkLoop identifies an fs.lock path whose symlinks do not resolve to a file.
	ErrFileLockSymlinkLoop = errors.New("too many levels of symbolic links")

	// ErrBackgroundNotReady identifies a background process that did not become ready.
	ErrBackgroundNotReady = errors.New("background process did not become ready")
	// ErrBackgroundExited identifies a background process that exited before it became ready.
	ErrBackgroundExited = errors.New("background process exited before it was ready")
	// ErrBackgroundStartFailed identifies a background process that could not be started.
	ErrBackgroundStartFailed = errors.New("cannot start background process")
)
