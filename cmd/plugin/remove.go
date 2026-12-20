package plugin

import (
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/ui"
)

func removeCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "remove <alias>",
		Short: "Remove a plugin declaration and its lock entry",
		Args:  cobra.ExactArgs(1),
	}
	parser := flags.NewStandardParser(flags.WithBoolFlag("purge", "", false, "Also delete the locked release for this platform from the shared local cache"))
	parser.RegisterFlags(command)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		if atmosConfig == nil {
			return errNoProject()
		}
		manager, err := newManager(cmd)
		if err != nil {
			return err
		}
		purge, err := cmd.Flags().GetBool("purge")
		if err != nil {
			return err
		}
		if purge {
			if err := manager.RemoveAndPurge(cmd.Context(), args[0]); err != nil {
				return err
			}
			ui.Successf("Removed plugin **%s** from the project and the local cache.", args[0])
			return nil
		}
		if err := manager.Remove(cmd.Context(), args[0]); err != nil {
			return err
		}
		ui.Successf("Removed plugin **%s** from the project.", args[0])
		return nil
	}
	return command
}

// uninstallCommand keeps the package declared so normal automatic restoration still applies.
func uninstallCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall <alias>",
		Short: "Delete the cached plugin for this platform, keeping the declaration and lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if atmosConfig == nil {
				return errNoProject()
			}
			manager, err := newManager(cmd)
			if err != nil {
				return err
			}
			if err := manager.Uninstall(cmd.Context(), args[0]); err != nil {
				return err
			}
			ui.Successf("Uninstalled plugin **%s** locally. Atmos will restore it when needed.", args[0])
			return nil
		},
	}
}
