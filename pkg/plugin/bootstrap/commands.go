// Package bootstrap discovers installed command exports before Cobra parses arguments.
package bootstrap

import (
	"context"
	"regexp"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/plugin/manifest"
	"github.com/cloudposse/atmos/pkg/schema"
)

// CommandShortcut describes an installed native command without starting it.
type CommandShortcut struct {
	Name, Alias, Description string
}

var shortcutName = regexp.MustCompile("^[a-z][a-z0-9-]*$")

// CommandShortcuts reads static metadata only. An absent or broken installation
// must leave other commands, including plugin repair commands, usable.
func CommandShortcuts(ctx context.Context, atmos *schema.AtmosConfiguration) ([]CommandShortcut, error) {
	defer perf.Track(atmos, "pluginbootstrap.CommandShortcuts")()
	aliases := enabledPackageAliases(atmos)
	if len(aliases) == 0 {
		return nil, nil
	}
	state, err := readSelections(ctx, atmos)
	if err != nil {
		return nil, err
	}
	file, err := pluginlock.Load(ProjectDirectory(atmos))
	if err != nil {
		return nil, err
	}
	cache, err := install.NewCache(atmos.Plugins.CacheDir)
	if err != nil {
		return nil, err
	}
	var shortcuts []CommandShortcut
	for _, alias := range aliases {
		declaration := atmos.Plugins.Packages[alias]
		if !hasCommandPackage(alias, &declaration, state, file) {
			continue
		}
		directory := packageDirectory(alias, state, file, cache)
		if shortcut, ok := installedShortcut(directory, alias, declaration.Command); ok {
			shortcuts = append(shortcuts, shortcut)
		}
	}
	return shortcuts, nil
}

func hasCommandPackage(alias string, declaration *schema.PluginPackage, state *config.Selections, file *pluginlock.File) bool {
	if _, local := state.Packages[alias]; local {
		return true
	}
	entry, ok := file.Spec.Packages[alias]
	if !ok || entry.Source != declaration.Source || entry.Constraint != declaration.Version {
		return false
	}
	for _, export := range entry.Exports {
		if export.Capability == "command" {
			return true
		}
	}
	return false
}

func installedShortcut(directory, alias, selection string) (CommandShortcut, bool) {
	if directory == "" {
		return CommandShortcut{}, false
	}
	definition, err := manifest.Load(directory)
	if err != nil {
		return CommandShortcut{}, false
	}
	registry, err := Descriptors()
	if err != nil {
		return CommandShortcut{}, false
	}
	bindings, err := registry.Discover(definition.Spec.Capabilities)
	if err != nil {
		return CommandShortcut{}, false
	}
	export, err := selectCommand(bindings, selection)
	if err != nil || !shortcutName.MatchString(export.Name) {
		return CommandShortcut{}, false
	}
	if enabled, ok := export.Metadata["shortcut"].(bool); ok && !enabled {
		return CommandShortcut{}, false
	}
	description, _ := export.Metadata["description"].(string)
	return CommandShortcut{Name: export.Name, Alias: alias, Description: description}, true
}
