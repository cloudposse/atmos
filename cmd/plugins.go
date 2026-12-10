package cmd

import (
	"context"

	"github.com/spf13/cobra"

	plugincmd "github.com/cloudposse/atmos/cmd/plugin"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

var releasePlugins func()

// preparePluginRegistry is the composition seam for command tests; production uses Bootstrap.
var preparePluginRegistry = bootstrap.Prepare

func clearPlugins() {
	if releasePlugins != nil {
		releasePlugins()
		releasePlugins = nil
	}
	plugincmd.SetAtmosConfig(nil)
	guard.SetActiveProfiles(nil)
}

// preparePlugins registers the plugin exports the configuration references before auth.
// It installs a missing package only when a referenced extension kind needs it, never
// for commands such as describe or list whose configuration references no plugin kind
// (see bootstrap.Prepare). Lifecycle and repair commands remain usable when an installed
// plugin is broken.
func preparePlugins(command *cobra.Command, config *schema.AtmosConfiguration) error {
	clearPlugins()
	plugincmd.SetAtmosConfig(config)
	// Plugin policy rules see the profiles this invocation applied as input.profiles.
	guard.SetActiveProfiles(config.ActiveProfiles)
	for current := command; current != nil; current = current.Parent() {
		if isTopLevelCommand(current) && (current.Name() == "plugin" || current.Name() == "version") {
			return nil
		}
	}
	cleanup, err := preparePluginRegistry(command.Context(), config)
	if err != nil {
		return err
	}
	releasePlugins = cleanup
	return nil
}

func registerPluginCommands(root *cobra.Command, config *schema.AtmosConfiguration) func() {
	defer perf.Track(config, "cmd.registerPluginCommands")()
	shortcuts, err := bootstrap.CommandShortcuts(context.Background(), config)
	if err != nil {
		log.Debug("Unable to discover installed plugin commands", "error", err)
		return func() {}
	}
	var commands []*cobra.Command
	counts := map[string]int{}
	for _, shortcut := range shortcuts {
		counts[shortcut.Name]++
	}
	for _, shortcut := range shortcuts {
		existing, _, _ := root.Find([]string{shortcut.Name})
		if shortcut.Name == "help" || shortcut.Name == "completion" || existing != root || counts[shortcut.Name] != 1 {
			log.Debug("Plugin command shortcut is in use", "command", shortcut.Name, "package", shortcut.Alias)
			continue
		}
		command := &cobra.Command{
			Annotations: map[string]string{nativeShortcutAnnotation: shortcut.Alias},
			Use:         shortcut.Name, Short: shortcut.Description, DisableFlagParsing: true,
			RunE: func(cmd *cobra.Command, args []string) error {
				streams := atmosio.GetContext()
				return bootstrap.Run(cmd.Context(), config, shortcut.Alias, args, bootstrap.Output{Stdout: streams.Data(), Stderr: streams.UI(), Export: shortcut.Name})
			},
		}
		root.AddCommand(command)
		commands = append(commands, command)
	}
	return func() { root.RemoveCommand(commands...) }
}

const nativeShortcutAnnotation = "atmos/native-plugin-command"

// pluginShortcutArgs separates root flags from the plugin's literal argument vector.
func pluginShortcutArgs(root *cobra.Command, args []string) ([]string, bool) {
	tail, ok := skipLeadingRootFlags(args)
	if !ok || len(tail) == 0 {
		return nil, false
	}
	command, _, err := root.Find(tail[:1])
	return tail, err == nil && command.Annotations[nativeShortcutAnnotation] != ""
}
