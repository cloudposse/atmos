package stack

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
)

const convertedManifestPermissions = 0o600

func newStackConvertCmd() *cobra.Command {
	var target, output string
	cmd := &cobra.Command{
		Use:     "convert <manifest> --to <yaml|hcl>",
		Short:   "Convert a stack manifest between YAML and native Atmos HCL",
		Example: "atmos stack convert stacks/dev.atmos.hcl --to yaml",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			src, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			result, err := manifest.Convert(args[0], src, target)
			if err != nil {
				return err
			}
			if output == "" {
				return data.Write(string(result))
			}
			return filesystem.NewOSFileSystem().WriteFileAtomic(output, result, convertedManifestPermissions)
		},
	}
	cmd.Flags().StringVarP(&target, "to", "t", "", "Target manifest format (yaml or hcl)")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Write to this file (defaults to stdout)")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func init() {
	cmd := newStackConvertCmd()
	stackCmd.AddCommand(cmd)
	internal.RegisterCommandMetadata(cmd, internal.WithDocumentationURL("https://atmos.tools/cli/commands/stack/stack-convert"))
}
