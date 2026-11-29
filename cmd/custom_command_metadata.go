package cmd

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// applyCustomCommandMetadata copies the help and lifecycle fields of a custom command config
// onto its cobra command: the long description, the examples, the deprecation message, and the
// experimental annotation that built-in experimental commands use.
func applyCustomCommandMetadata(cmd *cobra.Command, commandConfig *schema.Command) {
	if commandConfig.LongDescription != "" {
		cmd.Long = commandConfig.LongDescription
	}
	cmd.Example = customCommandExamples(commandConfig.Examples)
	cmd.Deprecated = commandConfig.Deprecated

	if commandConfig.Experimental {
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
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

// applyCustomFlagMetadata marks a registered custom command flag hidden or deprecated, as
// configured by its `internal` and `deprecated` fields, and names its `env` variable in help.
func applyCustomFlagMetadata(cmd *cobra.Command, flag *schema.CommandFlag) error {
	if flag.Env != "" {
		if registered := cmd.PersistentFlags().Lookup(flag.Name); registered != nil {
			registered.Usage = strings.TrimSpace(registered.Usage + " [env: " + flag.Env + "]")
		}
	}
	if flag.Internal {
		if err := cmd.PersistentFlags().MarkHidden(flag.Name); err != nil {
			return err
		}
	}
	if flag.Deprecated != "" {
		if err := cmd.PersistentFlags().MarkDeprecated(flag.Name, flag.Deprecated); err != nil {
			return err
		}
	}
	return nil
}

// applyCustomFlagEnvironment sets each flag the command line left unset from its `env` variable,
// so the value wins over the default and satisfies `required`. An empty variable counts as unset.
// The value goes through the flag's own parser, so a bool or int flag rejects a malformed value
// instead of silently reading it as false or zero. Custom command flags are always registered on
// PersistentFlags, which in-process dependency runs use without merging into Flags.
func applyCustomFlagEnvironment(cmd *cobra.Command, commandConfig *schema.Command) error {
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
		if err := cmd.PersistentFlags().Set(flag.Name, value); err != nil {
			return errUtils.Build(errUtils.ErrInvalidFlagValue).
				WithCause(err).
				WithExplanationf("Environment variable `%s` sets flag `--%s` of custom command `%s` to %q, which is not a valid value.", flag.Env, flag.Name, commandConfig.Name, value).
				WithHintf("Fix or unset `%s`, or pass `--%s` on the command line.", flag.Env, flag.Name).
				WithContext(customCommandKeyCommand, commandConfig.Name).
				WithContext("flag", flag.Name).
				WithContext("env", flag.Env).
				Err()
		}
	}
	return nil
}
