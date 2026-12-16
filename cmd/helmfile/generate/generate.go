package generate

import "github.com/spf13/cobra"

// GenerateCmd generates configurations for helmfile components.
var GenerateCmd = &cobra.Command{
	Use:                "generate",
	Short:              "Generate configurations for Helmfile components",
	Long:               "This command generates various configuration files for Helmfile components in Atmos.",
	FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: false},
	Args:               cobra.NoArgs,
}
