package cmd

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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

// Flag annotations that carry a custom command flag's `env`, `values`, deprecation message, and
// owning command on the flag itself. A child command shares its parent's persistent flag
// objects, so these travel with inherited flags to whichever command runs.
const (
	flagAnnotationEnv        = "atmos.io/env"
	flagAnnotationValues     = "atmos.io/values"
	flagAnnotationDeprecated = "atmos.io/deprecated"
	flagAnnotationCommand    = "atmos.io/command"
	// The prompt for a missing required flag reads its title and option source from these, so an
	// inherited required flag is prompted for on the child command like one of its own.
	flagAnnotationDescription = "atmos.io/description"
	flagAnnotationProvides    = "atmos.io/provides"
)

// applyCustomFlagMetadata hides a registered custom command flag that is `internal` or
// `deprecated`, names its `env` variable in help, and records its `env`, `values`, and
// deprecation message on the flag. A deprecated flag is only hidden here;
// warnDeprecatedCustomInputs prints its notice through the UI stream when it is used.
func applyCustomFlagMetadata(cmd *cobra.Command, flag *schema.CommandFlag) error {
	flags := cmd.PersistentFlags()
	if flag.Env != "" {
		if registered := flags.Lookup(flag.Name); registered != nil {
			registered.Usage = strings.TrimSpace(registered.Usage + " [env: " + flag.Env + "]")
		}
	}
	for key, values := range customFlagAnnotations(cmd.Name(), flag) {
		if err := flags.SetAnnotation(flag.Name, key, values); err != nil {
			return err
		}
	}
	if flag.Internal || flag.Deprecated != "" {
		if err := flags.MarkHidden(flag.Name); err != nil {
			return err
		}
	}
	return nil
}

// customFlagAnnotations returns the annotations that carry a flag's owning command, `env`,
// `values`, deprecation message, prompt title, and the kind of value it provides.
func customFlagAnnotations(commandName string, flag *schema.CommandFlag) map[string][]string {
	annotations := map[string][]string{flagAnnotationCommand: {commandName}}
	if flag.Env != "" {
		annotations[flagAnnotationEnv] = []string{flag.Env}
	}
	if len(flag.Values) > 0 {
		annotations[flagAnnotationValues] = flag.Values
	}
	if flag.Deprecated != "" {
		annotations[flagAnnotationDeprecated] = []string{flag.Deprecated}
	}
	description := flag.Description
	if description == "" {
		description = flag.Usage
	}
	if description != "" {
		annotations[flagAnnotationDescription] = []string{description}
	}
	if provides := flag.EffectiveProvides(); provides != "" {
		annotations[flagAnnotationProvides] = []string{provides}
	}
	return annotations
}

// customFlagsOf returns the custom command flags a run of cmd sees: its own persistent flags and
// those it inherits from parent custom commands. A flag of its own shadows an inherited one of
// the same name.
func customFlagsOf(cmd *cobra.Command) []*pflag.Flag {
	var result []*pflag.Flag
	seen := map[string]bool{}
	collect := func(flag *pflag.Flag) {
		if seen[flag.Name] || len(flag.Annotations[flagAnnotationCommand]) == 0 {
			return
		}
		seen[flag.Name] = true
		result = append(result, flag)
	}
	cmd.PersistentFlags().VisitAll(collect)
	cmd.InheritedFlags().VisitAll(collect)
	return result
}

// flagAnnotation returns the first value of a flag annotation, or "".
func flagAnnotation(flag *pflag.Flag, key string) string {
	if values := flag.Annotations[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

// warnDeprecatedCustomInputs prints a warning when a deprecated command runs, and for each
// deprecated flag, its own or inherited, set on the command line or through its `env` variable.
// The warnings go to the UI stream, so the command's own output stays pipeable. The fromEnv map
// holds the variable that set each flag.
func warnDeprecatedCustomInputs(cmd *cobra.Command, fromEnv map[string]string) {
	if message := cmd.Annotations[annotationDeprecated]; message != "" {
		ui.Warningf("Command %q is deprecated, %s", cmd.Name(), message)
	}
	for _, flag := range customFlagsOf(cmd) {
		message := flagAnnotation(flag, flagAnnotationDeprecated)
		if message == "" || !flag.Changed {
			continue
		}
		if env := fromEnv[flag.Name]; env != "" {
			ui.Warningf("Flag --%s (set by %s) has been deprecated, %s", flag.Name, env, message)
			continue
		}
		ui.Warningf("Flag --%s has been deprecated, %s", flag.Name, message)
	}
}

// applyCustomFlagEnvironment sets each custom command flag the run sees, its own or inherited
// from a parent custom command, that the command line left unset, from its `env` variable. The
// value wins over the default and satisfies `required`. An empty variable counts as unset. The
// value goes through the flag's own parser and its `values:` list, so a malformed value fails
// with an error that names the variable instead of the flag the user never typed. It returns the
// variable that set each flag, keyed by flag name.
func applyCustomFlagEnvironment(cmd *cobra.Command) (map[string]string, error) {
	fromEnv := map[string]string{}
	for _, flag := range customFlagsOf(cmd) {
		env := flagAnnotation(flag, flagAnnotationEnv)
		if env == "" || flag.Changed {
			continue
		}
		value, found := os.LookupEnv(env)
		if !found || value == "" {
			continue
		}
		values := flag.Annotations[flagAnnotationValues]
		err := pkgFlags.ValidateValue(flag.Name, value, values, pkgFlags.ValueKindFlag)
		if err == nil {
			err = flag.Value.Set(value)
		}
		if err != nil {
			return nil, invalidFlagEnvironmentValue(flag, env, value, err)
		}
		flag.Changed = true
		fromEnv[flag.Name] = env
	}
	return fromEnv, nil
}

// invalidFlagEnvironmentValue reports an `env` value a flag cannot accept, naming the variable.
func invalidFlagEnvironmentValue(flag *pflag.Flag, env, value string, cause error) error {
	commandName := flagAnnotation(flag, flagAnnotationCommand)
	values := flag.Annotations[flagAnnotationValues]
	// A values: rejection already wraps ErrInvalidFlagValue; wrapping it again would repeat the
	// "invalid value for flag" prefix in the message.
	builder := errUtils.Build(errUtils.ErrInvalidFlagValue).WithCause(cause)
	if errors.Is(cause, errUtils.ErrInvalidFlagValue) {
		builder = errUtils.Build(cause)
	}
	builder = builder.
		WithExplanationf("Environment variable `%s` sets flag `--%s` of custom command `%s` to %q, which is not a valid value.", env, flag.Name, commandName, value)
	if len(values) > 0 {
		builder = builder.WithHintf("Valid values: %s.", strings.Join(values, ", "))
	}
	return builder.
		WithHintf("Fix or unset `%s`, or pass `--%s` on the command line.", env, flag.Name).
		WithContext(customCommandKeyCommand, commandName).
		WithContext("flag", flag.Name).
		WithContext("env", env).
		Err()
}
