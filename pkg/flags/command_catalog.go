package flags

import (
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/flags/preprocess"
	"github.com/cloudposse/atmos/pkg/perf"
	terminalenv "github.com/cloudposse/atmos/pkg/terminal/env"
)

// CommandCatalog is an immutable view of registered commands and their flag
// spellings. Embedded clients use it without accessing mutable Cobra state.
type CommandCatalog struct {
	root        *commandEntry
	globalFlags *preprocess.Pipeline
}

type commandEntry struct {
	path       []string
	flags      map[string]string
	takesValue map[string]bool
	boolFlags  map[string]bool
	children   map[string]*commandEntry
	// group is true for a command that only groups subcommands and does not run on its own.
	group bool
}

// CompatibilityLookup supplies the registry's compatibility flags for a command path.
type CompatibilityLookup func(path []string) map[string]compat.CompatibilityFlag

// NewCommandCatalog snapshots the command tree after flag and command registration.
// Parsing and validation remain the responsibility of the invoked CLI command.
func NewCommandCatalog(root *cobra.Command, lookup CompatibilityLookup) *CommandCatalog {
	defer perf.Track(nil, "flags.NewCommandCatalog")()

	entry := snapshotCommand(root, nil, lookup)
	return &CommandCatalog{
		root: entry,
		globalFlags: GlobalFlagsRegistry().ValuePreprocessor(func(name string) bool {
			return entry.children[name] != nil
		}, preprocess.WithCommandValueMatcher(func(candidate, next string) bool {
			return commandNameIsFlagValue(entry, candidate, next)
		})),
	}
}

// commandNameIsFlagValue mirrors the root CLI rule: candidate is a flag value, not a command,
// when next names another root command that candidate (a command group without its own run
// function) does not contain. For example, in "--profile ci terraform plan" the profile is "ci".
func commandNameIsFlagValue(root *commandEntry, candidate, next string) bool {
	if root.children[next] == nil {
		return false
	}
	group := root.children[candidate]
	if group == nil || !group.group {
		return false
	}
	return group.children[next] == nil
}

func snapshotCommand(command *cobra.Command, path []string, lookup CompatibilityLookup) *commandEntry {
	entry := &commandEntry{
		path:       slices.Clone(path),
		flags:      make(map[string]string),
		takesValue: make(map[string]bool),
		boolFlags:  make(map[string]bool),
		children:   make(map[string]*commandEntry),
		group:      !command.Runnable() && command.HasSubCommands(),
	}
	if len(path) > 0 && lookup != nil {
		for name, flag := range lookup(path) {
			spelling := name
			if flag.Behavior == compat.MapToAtmosFlag {
				spelling = flag.Target
			}
			entry.flags[strings.TrimLeft(name, flagPrefix)] = spelling
		}
	}
	add := func(flag *pflag.Flag) {
		isBool := AcceptsBoolLiteral(flag, command.Root())
		entry.boolFlags[flag.Name] = isBool
		entry.flags[flag.Name] = longFlagPrefix + flag.Name
		entry.takesValue["--"+flag.Name] = flag.NoOptDefVal == ""
		if flag.Shorthand != "" {
			entry.boolFlags[flag.Shorthand] = isBool
			entry.flags[flag.Shorthand] = longFlagPrefix + flag.Name
			entry.takesValue["-"+flag.Shorthand] = flag.NoOptDefVal == ""
		}
	}
	command.InheritedFlags().VisitAll(add)
	command.PersistentFlags().VisitAll(add)
	command.Flags().VisitAll(add)
	for _, child := range command.Commands() {
		childEntry := snapshotCommand(child, append(slices.Clone(path), child.Name()), lookup)
		entry.children[child.Name()] = childEntry
		for _, alias := range child.Aliases {
			entry.children[alias] = childEntry
		}
	}
	return entry
}

// AcceptsBoolLiteral reports whether native CLI preprocessing folds a separate
// true/false value for this flag. The root docs flag also accepts output formats.
func AcceptsBoolLiteral(flag *pflag.Flag, root *cobra.Command) bool {
	defer perf.Track(nil, "flags.AcceptsBoolLiteral")()

	return flag.Value.Type() == "bool" || flag == root.PersistentFlags().Lookup("docs")
}

// Names returns a sorted copy of the available top-level command names and aliases.
func (c *CommandCatalog) Names() []string {
	defer perf.Track(nil, "flags.CommandCatalog.Names")()

	if c == nil || c.root == nil {
		return nil
	}
	names := slices.Collect(maps.Keys(c.root.children))
	slices.Sort(names)
	return names
}

// FlagName resolves a bare flag key using registered native and compatibility
// flags. Explicit dash prefixes and unknown flags are passed through to the CLI.
func (c *CommandCatalog) FlagName(argv []string, key string) string {
	defer perf.Track(nil, "flags.CommandCatalog.FlagName")()

	if strings.HasPrefix(key, flagPrefix) {
		return key
	}
	if c == nil || c.root == nil || len(argv) == 0 {
		return longFlagPrefix + key
	}
	entry := c.root.children[argv[0]]
	if entry == nil {
		return longFlagPrefix + key
	}
	entry = entry.resolve(argv[1:])
	if name := entry.flags[key]; name != "" {
		return name
	}
	return longFlagPrefix + key
}

// resolve follows subcommands while skipping registered flags and their values.
// Unknown tokens end discovery; the actual command parser remains authoritative.
func (entry *commandEntry) resolve(args []string) *commandEntry {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == endOfOptionsArg {
			break
		}
		if strings.HasPrefix(arg, flagPrefix) {
			// A required shorthand value can share its token, as in -C/tmp/project.
			if len(arg) > 2 && entry.takesValue[arg[:2]] {
				continue
			}
			name, _, hasValue := strings.Cut(arg, flagAssignmentSeparator)
			takesValue, known := entry.takesValue[name]
			if !known {
				break
			}
			boolValue := i+1 < len(args) && terminalenv.ShouldFoldBoolValue(arg, args[i+1], entry.isBoolFlag)
			if !hasValue && (takesValue || boolValue) {
				i++
			}
			continue
		}
		child := entry.children[arg]
		if child == nil {
			break
		}
		entry = child
	}
	return entry
}

func (entry *commandEntry) isBoolFlag(name string) bool {
	return entry.boolFlags[name]
}
