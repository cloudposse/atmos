package cmd

import (
	"strings"

	"github.com/spf13/cobra"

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
// configured by its `internal` and `deprecated` fields.
func applyCustomFlagMetadata(cmd *cobra.Command, flag *schema.CommandFlag) error {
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
