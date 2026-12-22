package io

import (
	stdio "io"
	"regexp"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Context provides access to I/O channels and masking.
// This is the main entry point for I/O operations.
//
// Key Principle: I/O layer provides CHANNELS and MASKING, not formatting or terminal detection.
// - Channels: Where does output go? (stdout, stderr, stdin)
// - Masking: Secret redaction for security
//
// ALL output must flow through Write() for automatic masking.
// The UI layer (pkg/ui/) handles formatting and rendering.
// The terminal layer (pkg/terminal/) handles TTY detection and capabilities.
type Context interface {
	// Primary output method - ALL writes should go through this for masking
	Write(stream Stream, content string) error

	// Channel access - explicit and clear (deprecated - use Write() instead)
	Data() stdio.Writer  // stdout - for pipeable data (JSON, YAML, results)
	UI() stdio.Writer    // stderr - for human messages (status, errors, prompts)
	Input() stdio.Reader // stdin - for user input

	// Raw channels (unmasked - requires justification)
	RawData() stdio.Writer // Unmasked stdout
	RawUI() stdio.Writer   // Unmasked stderr

	// Configuration
	Config() *Config

	// Output masking
	Masker() Masker

	// Legacy compatibility (deprecated - use Data()/UI() instead)
	Streams() Streams
}

// Streams provides access to input/output streams with automatic masking.
// Deprecated: Use Context.Data()/UI() directly instead.
// This interface exists for backward compatibility during migration.
type Streams interface {
	// Input returns the input stream (typically stdin).
	Input() stdio.Reader

	// Output returns the output stream (typically stdout) with automatic masking.
	// Deprecated: Use Context.Data() instead.
	Output() stdio.Writer

	// Error returns the error stream (typically stderr) with automatic masking.
	// Deprecated: Use Context.UI() instead.
	Error() stdio.Writer

	// RawOutput returns the unmasked output stream.
	// Use only when absolutely necessary (e.g., binary output).
	// Requires explicit justification in code review.
	// Deprecated: Use Context.RawData() instead.
	RawOutput() stdio.Writer

	// RawError returns the unmasked error stream.
	// Use only when absolutely necessary.
	// Requires explicit justification in code review.
	// Deprecated: Use Context.RawUI() instead.
	RawError() stdio.Writer
}

// Masker handles automatic masking of sensitive data in output.
type Masker interface {
	// RegisterValue registers a literal value to be masked.
	// The value will be replaced with ***MASKED*** in all output.
	RegisterValue(value string)

	// RegisterSecret registers a secret with encoding variations.
	// Automatically registers base64, URL, and JSON encoded versions.
	RegisterSecret(secret string)

	// RegisterPattern registers a regex pattern to mask.
	// Returns an error for invalid patterns or unbounded matches that can cross lines.
	RegisterPattern(pattern string) error

	// RegisterRegex registers a compiled regex pattern to mask.
	// Returns an error for unbounded matches that can cross lines.
	RegisterRegex(pattern *regexp.Regexp) error

	// RegisterAWSAccessKey registers an AWS access key and attempts to mask the paired secret key.
	RegisterAWSAccessKey(accessKeyID string)

	// Mask applies all registered masks to the input string.
	Mask(input string) string

	// HoldbackLen returns how many trailing bytes of s a streaming writer must withhold until more
	// output arrives, so that emitting s[:len(s)-n] can never split a registered secret across two
	// writes. The held suffix is the longest suffix of s that is a proper prefix of a registered
	// literal (including whitespace-tolerant multiline and folded renderings); the cut point is also
	// moved left so it never falls inside a complete literal occurrence. When lineBoundary is true
	// and regex patterns are registered, the unfinished last line (after the last '\n' or '\r') is
	// withheld too because a regex match can begin anywhere. It returns 0 when masking is disabled.
	HoldbackLen(s string, lineBoundary bool) int

	// ContainsSecret reports whether the input contains any registered secret literal
	// (as a substring). Unlike Mask, this is NOT gated on the enabled flag: it is used
	// to keep secrets off disk (e.g. out of Terraform varfiles) regardless of whether
	// display masking is enabled via --mask.
	ContainsSecret(value string) bool

	// MatchesSecret reports whether the input contains a registered secret literal or matches
	// a registered secret pattern (for example a GitHub token). Like ContainsSecret, it is NOT
	// gated on the enabled flag: it is used to warn about secrets written to disk even when
	// display masking is disabled via --mask=false.
	MatchesSecret(value string) bool

	// Clear removes all registered masks.
	Clear()

	// Count returns the number of registered masks.
	Count() int

	// Enabled returns whether masking is enabled.
	Enabled() bool

	// SetEnabled updates whether masking is enabled. Used to reconcile the masker with the
	// resolved `--mask` flag after CLI flags are parsed (the masker may be created before then).
	SetEnabled(enabled bool)

	// SetReplacement updates the string used when masking values.
	SetReplacement(replacement string)

	// Replacement returns the configured mask replacement string.
	Replacement() string
}

// Config holds I/O configuration for channels and masking.
type Config struct {
	// From global flags
	RedirectStderr string
	DisableMasking bool // --disable-masking flag for debugging

	// From atmos.yaml
	AtmosConfig schema.AtmosConfiguration
}

// Stream identifies an I/O stream for writing output.
// Used with Context.Write(stream, content) for centralized masking.
type Stream int

const (
	DataStream Stream = iota // stdout - for pipeable data (JSON, YAML, results)
	UIStream                 // stderr - for human messages (status, errors, prompts)
)

// String returns the string representation of the stream.
func (s Stream) String() string {
	defer perf.Track(nil, "io.Stream.String")()

	switch s {
	case DataStream:
		return "data"
	case UIStream:
		return "ui"
	default:
		return "unknown"
	}
}
