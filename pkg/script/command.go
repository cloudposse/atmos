package script

import (
	"context"

	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
)

// CommandSpec describes a standalone program's command-line interface using the
// same flag and positional argument definitions as native Atmos commands.
type CommandSpec struct {
	Name, Description string
	Args              []*flags.PositionalArgSpec
	Flags             []flags.Flag
	// LongDescription is the body of the program's --help. Description stays the one-line summary.
	LongDescription string
	// Examples are shell snippets shown in the EXAMPLES section of --help.
	Examples []string
	// Experimental subjects the program to settings.experimental, like an experimental command.
	Experimental bool
	// Deprecated is the message printed each time the program runs. Empty means not deprecated.
	Deprecated string
	// FlagStatus holds the help and lifecycle state of declared flags, keyed by flag name.
	FlagStatus map[string]FlagStatus
}

// FlagStatus is the help and lifecycle state of one declared flag.
type FlagStatus struct {
	// Internal hides the flag from help while it keeps working.
	Internal bool
	// Deprecated is the message printed when the flag is used. Empty means not deprecated.
	Deprecated string
}

// CommandInput contains validated inputs, or Help when only usage was requested.
// Optional positional arguments that were omitted have a nil value.
type CommandInput struct {
	Args, Flags map[string]any
	Help        bool
	// Usage turns a rejection of the parsed input, such as a failed validate callback, into the
	// host's usage error: exit status 2, the usage line, and a --help hint. Nil when the host has
	// no such presentation.
	Usage func(cause error) error
}

// UsageFailure carries a host-presented usage error through a language runtime unchanged. The user
// mistyped the command line; the script did not fail, so the runtime reports Err as-is, without a
// language prefix or a traceback.
type UsageFailure struct{ Err error }

// Error returns the usage message.
func (u *UsageFailure) Error() string {
	defer perf.Track(nil, "script.UsageFailure.Error")()

	return u.Err.Error()
}

// Unwrap exposes the usage error so errors.Is sees ErrScriptUsage.
func (u *UsageFailure) Unwrap() error {
	defer perf.Track(nil, "script.UsageFailure.Unwrap")()

	return u.Err
}

// HostRefusal carries the host's refusal to run a program through a language runtime unchanged,
// for example settings.experimental disabling a program that declares itself experimental. The
// script did not fail, so the runtime reports Err as-is, without a language prefix or a traceback.
type HostRefusal struct{ Err error }

// Error returns the refusal message.
func (r *HostRefusal) Error() string {
	defer perf.Track(nil, "script.HostRefusal.Error")()

	return r.Err.Error()
}

// Unwrap exposes the refusal so errors.Is sees its sentinel.
func (r *HostRefusal) Unwrap() error {
	defer perf.Track(nil, "script.HostRefusal.Unwrap")()

	return r.Err
}

// CommandParser is the host boundary for standalone command parsing and help.
// The language runtime calls user functions only after parsing succeeds.
type CommandParser func(context.Context, CommandSpec) (CommandInput, error)
