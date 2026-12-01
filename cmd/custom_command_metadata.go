package cmd

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
	pkgFlags "github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// annotationDeprecated carries a deprecated custom command's message. Atmos prints the notice
// itself through the UI stream rather than through Cobra's Deprecated field, which writes the
// notice to the command's output stream, the same stdout as the command's data.
const annotationDeprecated = "atmos.io/deprecated"

// applyCustomCommandMetadata copies the help and lifecycle fields of a custom command config
// onto its cobra command: the long description, the examples, the deprecation message, and the
// experimental annotation that built-in experimental commands use. A deprecated command is
// hidden from help listings and completion, as Cobra hides its own deprecated commands.
func applyCustomCommandMetadata(cmd *cobra.Command, commandConfig *schema.Command) {
	if commandConfig.LongDescription != "" {
		cmd.Long = commandConfig.LongDescription
	}
	cmd.Example = customCommandExamples(commandConfig.Examples)

	if commandConfig.Deprecated != "" || commandConfig.Experimental {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
	}
	if commandConfig.Deprecated != "" {
		cmd.Hidden = true
		cmd.Annotations[annotationDeprecated] = commandConfig.Deprecated
	}
	if commandConfig.Experimental {
		cmd.Annotations[annotationExperimental] = annotationValueTrue
	}
}

// customCommandExamples joins the configured examples into one block for the EXAMPLES section
// of help, with a blank line between examples. Empty entries are dropped.
func customCommandExamples(examples []string) string {
	parts := make([]string, 0, len(examples))
	for _, example := range examples {
		if trimmed := strings.TrimSpace(example); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, "\n\n")
}

// applyCustomFlagMetadata hides a registered custom command flag that is `internal` or
// `deprecated`, and names its `env` variable in help. A deprecated flag is only hidden here;
// warnDeprecatedCustomInputs prints its notice through the UI stream when it is used.
func applyCustomFlagMetadata(cmd *cobra.Command, flag *schema.CommandFlag) error {
	if flag.Env != "" {
		if registered := cmd.PersistentFlags().Lookup(flag.Name); registered != nil {
			registered.Usage = strings.TrimSpace(registered.Usage + " [env: " + flag.Env + "]")
		}
	}
	if flag.Internal || flag.Deprecated != "" {
		if err := cmd.PersistentFlags().MarkHidden(flag.Name); err != nil {
			return err
		}
	}
	return nil
}

// warnDeprecatedCustomInputs prints a warning when a deprecated command runs, and for each
// deprecated flag set on the command line or through its `env` variable. The warnings go to the
// UI stream, so the command's own output stays pipeable.
func warnDeprecatedCustomInputs(cmd *cobra.Command, commandConfig *schema.Command, fromEnv map[string]bool) {
	if message := cmd.Annotations[annotationDeprecated]; message != "" {
		ui.Warningf("Command %q is deprecated, %s", cmd.Name(), message)
	}
	for i := range commandConfig.Flags {
		flag := &commandConfig.Flags[i]
		registered := cmd.PersistentFlags().Lookup(flag.Name)
		if flag.Deprecated == "" || registered == nil || !registered.Changed {
			continue
		}
		if fromEnv[flag.Name] {
			ui.Warningf("Flag --%s (set by %s) has been deprecated, %s", flag.Name, flag.Env, flag.Deprecated)
			continue
		}
		ui.Warningf("Flag --%s has been deprecated, %s", flag.Name, flag.Deprecated)
	}
}

// applyCustomFlagEnvironment sets each flag the command line left unset from its `env` variable,
// so the value wins over the default and satisfies `required`. An empty variable counts as unset.
// The value goes through the flag's own parser and its `values:` list, so a malformed value fails
// with an error that names the variable instead of the flag the user never typed. Custom command
// flags are always registered on PersistentFlags, which in-process dependency runs use without
// merging into Flags. It returns the names of the flags it set.
func applyCustomFlagEnvironment(cmd *cobra.Command, commandConfig *schema.Command) (map[string]bool, error) {
	fromEnv := map[string]bool{}
	for i := range commandConfig.Flags {
		flag := &commandConfig.Flags[i]
		if flag.Env == "" {
			continue
		}
		value, found := os.LookupEnv(flag.Env)
		registered := cmd.PersistentFlags().Lookup(flag.Name)
		if !found || value == "" || registered == nil || registered.Changed {
			continue
		}
		err := pkgFlags.ValidateValue(flag.Name, value, flag.Values, pkgFlags.ValueKindFlag)
		if err == nil {
			err = cmd.PersistentFlags().Set(flag.Name, value)
		}
		if err != nil {
			return nil, invalidFlagEnvironmentValue(commandConfig.Name, flag, value, err)
		}
		fromEnv[flag.Name] = true
	}
	return fromEnv, nil
}

// invalidFlagEnvironmentValue reports an `env` value a flag cannot accept, naming the variable.
func invalidFlagEnvironmentValue(commandName string, flag *schema.CommandFlag, value string, cause error) error {
	// A values: rejection already wraps ErrInvalidFlagValue; wrapping it again would repeat the
	// "invalid value for flag" prefix in the message.
	builder := errUtils.Build(errUtils.ErrInvalidFlagValue).WithCause(cause)
	if errors.Is(cause, errUtils.ErrInvalidFlagValue) {
		builder = errUtils.Build(cause)
	}
	builder = builder.
		WithExplanationf("Environment variable `%s` sets flag `--%s` of custom command `%s` to %q, which is not a valid value.", flag.Env, flag.Name, commandName, value)
	if len(flag.Values) > 0 {
		builder = builder.WithHintf("Valid values: %s.", strings.Join(flag.Values, ", "))
	}
	return builder.
		WithHintf("Fix or unset `%s`, or pass `--%s` on the command line.", flag.Env, flag.Name).
		WithContext(customCommandKeyCommand, commandName).
		WithContext("flag", flag.Name).
		WithContext("env", flag.Env).
		Err()
}
