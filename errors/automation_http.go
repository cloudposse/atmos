package errors

import "errors"

// Errors for the http step's response limits, response_file streaming, and checksum verification.
var (
	// ErrHTTPStepResponseTooLarge identifies an in-memory http response body larger than the limit.
	ErrHTTPStepResponseTooLarge = errors.New("http response body exceeds the in-memory limit")
	// ErrHTTPStepChecksumMismatch identifies a streamed http response whose digest differs from checksum.
	ErrHTTPStepChecksumMismatch = errors.New("http response checksum mismatch")
	// ErrHTTPStepInvalidChecksum identifies an http step checksum that cannot be parsed.
	ErrHTTPStepInvalidChecksum = errors.New("invalid checksum for http step")
	// ErrHTTPStepChecksumRequiresFile identifies an http step checksum set without response_file.
	ErrHTTPStepChecksumRequiresFile = errors.New("http step checksum requires response_file")
	// ErrHTTPStepResponseFileExpect identifies expect.response combined with response_file.
	ErrHTTPStepResponseFileExpect = errors.New("http step cannot match expect.response when streaming to response_file")
	// ErrHTTPStepResponseFileInvalid identifies a response_file destination that cannot be written.
	ErrHTTPStepResponseFileInvalid = errors.New("invalid response_file for http step")
)
