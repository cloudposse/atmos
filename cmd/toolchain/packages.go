package toolchain

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

func packagesCommand() *cobra.Command {
	group := &cobra.Command{Use: "packages", Short: "Inspect and install project system packages"}
	status := &cobra.Command{
		Use:   "status",
		Short: "Show system package requirements and selected providers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := toolchain.RunPackageRequests(cmd.Context(), args, toolchain.PackageOptions{Action: "status", OnlyPackages: true})
			return err
		},
	}
	parser := newInstallParser()
	install := &cobra.Command{
		Use:   "install [package[@version]...]",
		Short: "Install declared system packages",
		RunE: func(cmd *cobra.Command, args []string) error {
			options, err := installOptions(cmd, args, parser)
			if err != nil {
				return err
			}
			_, err = packageInstall(cmd, args, true, options)
			return err
		},
	}
	parser.RegisterFlags(install)
	internal.RegisterCommandMetadata(group, internal.WithDocumentationURL("https://atmos.tools/cli/commands/toolchain/packages"))
	group.AddCommand(status, install)
	return group
}

func packageInstall(cmd *cobra.Command, args []string, only bool, o toolchain.PackageOptions) (bool, error) {
	o.OnlyPackages = only
	o.Action = "install"
	if preview, _ := cmd.Flags().GetBool("dry-run"); preview {
		o.Action = "preview"
	}
	if live, _ := cmd.Flags().GetBool("viewport"); live {
		o.Display = step.RunInstallViewport
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	return toolchain.RunPackageRequests(ctx, args, o)
}
