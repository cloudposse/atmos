package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/script"
	"github.com/cloudposse/atmos/pkg/ui"
)

// standaloneParserOptions configures how a standalone program's command line is handled.
type standaloneParserOptions struct {
	// experimentalMode is settings.experimental, applied to programs declared experimental.
	experimentalMode string
}

// standaloneParserOption configures standaloneCommandParser.
type standaloneParserOption func(*standaloneParserOptions)

// withExperimentalMode applies settings.experimental to programs that declare themselves
// experimental. Without it, the default mode (warn-daily) applies.
func withExperimentalMode(mode string) standaloneParserOption {
	return func(o *standaloneParserOptions) {
		o.experimentalMode = mode
	}
}

// applyStandaloneCommandMetadata copies a program's help and lifecycle declarations onto its
// command: the long description, the examples, the deprecation message, and the experimental
// annotation that marks built-in experimental commands.
func applyStandaloneCommandMetadata(cmd *cobra.Command, spec *script.CommandSpec) {
	defer perf.Track(nil, "cmd.applyStandaloneCommandMetadata")()

	if spec.LongDescription != "" {
		cmd.Long = spec.LongDescription
	}
	cmd.Example = indentStandaloneExamples(customCommandExamples(spec.Examples))
	cmd.Deprecated = spec.Deprecated
	if spec.Experimental {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		cmd.Annotations[annotationExperimental] = annotationValueTrue
		// A standalone program's help uses Cobra's plain template, which has no badge of its own,
		// so the help body opens with the same [EXPERIMENTAL] marker Atmos help shows.
		body := cmd.Long
		if body == "" {
			body = cmd.Short
		}
		cmd.Long = strings.TrimSpace(experimentalHelpBadge + "\n\n" + body)
	}
}

// experimentalHelpBadge marks an experimental program at the top of its help.
const experimentalHelpBadge = "[EXPERIMENTAL]"

// indentStandaloneExamples indents every example line under the Examples heading of the plain
// help template, as Cobra's own examples are written.
func indentStandaloneExamples(examples string) string {
	if examples == "" {
		return ""
	}
	lines := strings.Split(examples, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = "  " + line
		}
	}
	return strings.Join(lines, "\n")
}

// markStandaloneFlags hides internal flags and marks deprecated flags. The pflag parser prints a
// deprecated flag's notice to the flag set's output, so that output is pointed at the UI stream:
// the program's stdout is its data channel and must stay pipeable.
func markStandaloneFlags(cmd *cobra.Command, status map[string]script.FlagStatus) error {
	defer perf.Track(nil, "cmd.markStandaloneFlags")()

	if len(status) > 0 {
		cmd.Flags().SetOutput(uiWriter{})
	}
	for _, name := range sortedFlagNames(status) {
		state := status[name]
		if state.Internal {
			if err := cmd.Flags().MarkHidden(name); err != nil {
				return err
			}
		}
		if state.Deprecated != "" {
			if err := cmd.Flags().MarkDeprecated(name, state.Deprecated); err != nil {
				return err
			}
		}
	}
	return nil
}

// startStandaloneRun prints the program's deprecation notice, with the same wording Atmos uses for
// commands, and applies settings.experimental to a program declared experimental. It runs only
// for a real run, never for --help. A refusal is the host's, not the script's, so it is reported
// without a traceback.
func startStandaloneRun(cmd *cobra.Command, spec *script.CommandSpec, invoked string, options standaloneParserOptions) error {
	defer perf.Track(nil, "cmd.startStandaloneRun")()

	if spec.Deprecated != "" {
		ui.Writeln(fmt.Sprintf("Command %q is deprecated, %s", spec.Name, spec.Deprecated))
	}
	if !spec.Experimental {
		return nil
	}
	// Key the once-a-day warning by the program, so it cannot collide with a built-in command.
	if err := experimentalCommandError(cmd, spec.Name, "script:"+invoked, options.experimentalMode); err != nil {
		return &script.HostRefusal{Err: err}
	}
	return nil
}

// uiWriter writes to the UI stream (stderr), where status notices belong.
type uiWriter struct{}

// Write sends p to the UI stream.
func (uiWriter) Write(p []byte) (int, error) {
	ui.Write(string(p))
	return len(p), nil
}

// sortedFlagNames returns the flag names of status in a stable order, so notices print predictably.
func sortedFlagNames(status map[string]script.FlagStatus) []string {
	names := make([]string, 0, len(status))
	for name := range status {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
