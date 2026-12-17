package preprocess

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
)

// FlagInfo represents the information needed about a flag for preprocessing.
// This interface matches the methods needed from flags.Flag, avoiding circular imports.
type FlagInfo interface {
	// GetName returns the flag's name (e.g., "identity").
	GetName() string
	// GetShorthand returns the flag's shorthand (e.g., "i").
	GetShorthand() string
	// GetNoOptDefVal returns the flag's NoOptDefVal sentinel value.
	GetNoOptDefVal() string
	// GetNoOptDefValConsumesNextArg reports whether "--flag value" should be
	// rewritten to "--flag=value".
	GetNoOptDefValConsumesNextArg() bool
}

// NoOptDefValPreprocessor rewrites space-separated syntax to equals syntax
// for flags with NoOptDefVal set.
//
// This works around a Cobra/pflag limitation where NoOptDefVal only works with
// equals syntax (--flag=value), not space-separated syntax (--flag value).
// See: https://github.com/spf13/pflag/issues/134, pflag#321, cobra#1962
//
// Example transformation:
//
//	Input:  ["--identity", "prod", "plan"]
//	Output: ["--identity=prod", "plan"]
//
// Without preprocessing, "prod" would be treated as a positional argument
// because Cobra's NoOptDefVal assumes the user wants the default value
// when no equals sign is present.
type NoOptDefValPreprocessor struct {
	flags []FlagInfo
	// isCommand reports whether a token is a command name (or alias). When set, a token that names a
	// command is never folded into the preceding flag, so "--pager terraform plan" keeps "terraform"
	// as the command. An explicit "--flag=terraform" is unaffected.
	isCommand func(string) bool
	// commandIsValue reports whether a command name that follows the flag is nevertheless the
	// flag's value, given the token after it. It resolves "--profile ci terraform plan", where the
	// profile is named like the ci command, but terraform cannot follow ci.
	commandIsValue func(candidate, next string) bool
}

// NoOptDefValOption configures a NoOptDefValPreprocessor.
type NoOptDefValOption func(*NoOptDefValPreprocessor)

// WithCommandMatcher tells the preprocessor which tokens are command names, so it does not fold
// a command name into a preceding NoOptDefVal flag. A nil matcher is ignored.
func WithCommandMatcher(isCommand func(string) bool) NoOptDefValOption {
	defer perf.Track(nil, "preprocess.WithCommandMatcher")()

	return func(p *NoOptDefValPreprocessor) {
		if isCommand != nil {
			p.isCommand = isCommand
		}
	}
}

// WithCommandValueMatcher tells the preprocessor when a command name that follows a NoOptDefVal
// flag is the flag's value instead of the command. The matcher receives that name and the token
// after it, and returns true when the two cannot form a command line, for example when the next
// token starts another command that the first one has no subcommand for. A nil matcher is ignored.
func WithCommandValueMatcher(commandIsValue func(candidate, next string) bool) NoOptDefValOption {
	defer perf.Track(nil, "preprocess.WithCommandValueMatcher")()

	return func(p *NoOptDefValPreprocessor) {
		if commandIsValue != nil {
			p.commandIsValue = commandIsValue
		}
	}
}

// NewNoOptDefValPreprocessor creates a new preprocessor with the given flags.
// The flags slice should contain all flags that may have NoOptDefVal set.
func NewNoOptDefValPreprocessor(flags []FlagInfo, opts ...NoOptDefValOption) *NoOptDefValPreprocessor {
	defer perf.Track(nil, "preprocess.NewNoOptDefValPreprocessor")()

	p := &NoOptDefValPreprocessor{
		flags: flags,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Preprocess rewrites space-separated flag syntax to equals syntax
// for flags that have NoOptDefVal set.
func (p *NoOptDefValPreprocessor) Preprocess(args []string) []string {
	defer perf.Track(nil, "preprocess.NoOptDefValPreprocessor.Preprocess")()

	if len(p.flags) == 0 {
		return args
	}

	noOptDefValFlags := p.buildNoOptDefValFlagsSet()

	// If no flags have NoOptDefVal, return args unchanged.
	if len(noOptDefValFlags) == 0 {
		return args
	}

	return p.preprocessArgs(args, noOptDefValFlags)
}

// buildNoOptDefValFlagsSet builds a set of flag names (long and short) that have NoOptDefVal
// and allow space-separated optional values.
func (p *NoOptDefValPreprocessor) buildNoOptDefValFlagsSet() map[string]bool {
	defer perf.Track(nil, "preprocess.NoOptDefValPreprocessor.buildNoOptDefValFlagsSet")()

	noOptDefValFlags := make(map[string]bool)
	for _, flag := range p.flags {
		if flag.GetNoOptDefVal() != "" && flag.GetNoOptDefValConsumesNextArg() {
			noOptDefValFlags[flag.GetName()] = true
			if shorthand := flag.GetShorthand(); shorthand != "" {
				noOptDefValFlags[shorthand] = true
			}
		}
	}
	return noOptDefValFlags
}

// preprocessArgs preprocesses args to rewrite space-separated syntax to equals syntax for NoOptDefVal flags.
func (p *NoOptDefValPreprocessor) preprocessArgs(args []string, noOptDefValFlags map[string]bool) []string {
	defer perf.Track(nil, "preprocess.NoOptDefValPreprocessor.preprocessArgs")()

	result := make([]string, 0, len(args))
	// commandSeen records that a positional argument (the command) has appeared. Command names are
	// only recognized before it; after it, a following word is a flag value even if it names a command.
	commandSeen := false
	for i := 0; i < len(args); i++ {
		arg := args[i]

		// Skip non-flag arguments.
		if !isFlagArg(arg) {
			result = append(result, arg)
			commandSeen = true
			continue
		}

		// Process flag argument.
		processed, skip := p.processFlagArg(arg, args, i, noOptDefValFlags, commandSeen)
		result = append(result, processed)
		if skip {
			i++ // Skip the next arg (already consumed).
		}
	}

	return result
}

// processFlagArg processes a single flag argument and returns the processed arg and whether to skip next arg.
func (p *NoOptDefValPreprocessor) processFlagArg(arg string, args []string, i int, noOptDefValFlags map[string]bool, commandSeen bool) (string, bool) {
	defer perf.Track(nil, "preprocess.NoOptDefValPreprocessor.processFlagArg")()

	// Keep arg unchanged if it already has equals syntax.
	if hasSeparatedValue(arg) {
		return arg, false
	}

	// Extract flag name and check if it has NoOptDefVal.
	flagName := extractFlagName(arg)
	if !noOptDefValFlags[flagName] {
		return arg, false
	}

	// Check if there's a value following the flag.
	if !p.hasValueFollowing(args, i, commandSeen) {
		return arg, false
	}

	// Combine flag with following value using equals syntax.
	combined := arg + "=" + args[i+1]
	return combined, true
}

// hasValueFollowing checks if there's a value following the flag at position i.
func (p *NoOptDefValPreprocessor) hasValueFollowing(args []string, i int, commandSeen bool) bool {
	defer perf.Track(nil, "preprocess.NoOptDefValPreprocessor.hasValueFollowing")()

	if i+1 >= len(args) || isFlagArg(args[i+1]) {
		return false
	}
	if commandSeen || p.isCommand == nil || !p.isCommand(args[i+1]) {
		return true
	}
	// Before the command, a command name is the next command, not this flag's value, unless the
	// token after it shows that the name cannot be the command.
	return p.commandIsValue != nil && i+2 < len(args) && !isFlagArg(args[i+2]) && p.commandIsValue(args[i+1], args[i+2])
}

// isFlagArg returns true if the arg looks like a flag (starts with - or --).
func isFlagArg(arg string) bool {
	return len(arg) > 0 && arg[0] == '-'
}

// hasSeparatedValue returns true if the flag already has equals syntax (--flag=value or -f=value).
// This checks if the argument contains an '=' character, indicating the value is attached to the flag.
func hasSeparatedValue(arg string) bool {
	return strings.Contains(arg, "=")
}

// extractFlagName extracts the flag name from --flag or -f.
// Examples: --identity → identity, -i → i, --stack → stack.
func extractFlagName(arg string) string {
	// Strip leading dashes.
	name := arg
	for len(name) > 0 && name[0] == '-' {
		name = name[1:]
	}
	return name
}
