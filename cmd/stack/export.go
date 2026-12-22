package stack

import (
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/internal/exec"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/schema"
)

func newStackExportCmd() *cobra.Command {
	var stack, format string
	cmd := &cobra.Command{
		Use:     "export --stack <name> [--format <yaml|hcl>]",
		Short:   "Export a Starlark stack without resolving outputs",
		Example: "atmos stack export --stack prod --format hcl",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, err := cfg.InitCliConfigWithContext(cmd.Context(), schema.ConfigAndStacksInfo{}, true)
			if err != nil {
				return err
			}
			result, err := exec.ExportStack(cmd.Context(), &config, stack, format)
			if err != nil {
				return err
			}
			return data.Write(string(result))
		},
	}
	cmd.Flags().StringVarP(&stack, "stack", "s", "", "Logical stack name")
	cmd.Flags().StringVarP(&format, "format", "f", "yaml", "Manifest format (yaml or hcl)")
	_ = cmd.MarkFlagRequired("stack")
	internal.RegisterCommandMetadata(cmd, internal.WithDocumentationURL("https://atmos.tools/cli/commands/stack/stack-export"))
	return cmd
}

func init() { stackCmd.AddCommand(newStackExportCmd()) }
