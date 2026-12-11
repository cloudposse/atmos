// Package bootstrap discovers installed command exports before Cobra parses arguments.
package bootstrap

import (
	"context"
	"maps"
	"regexp"
	"slices"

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
	instanceFlag             string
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
	groups := make(map[string][]CommandShortcut)
	for _, alias := range aliases {
		declaration := atmos.Plugins.Packages[alias]
		if !hasCommandPackage(alias, &declaration, state, file) {
			continue
		}
		directory := packageDirectory(alias, state, file, cache)
		if shortcut, ok := installedShortcut(directory, alias, declaration.Command); ok {
			groups[shortcut.Name] = append(groups[shortcut.Name], shortcut)
		}
	}
	var shortcuts []CommandShortcut
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		if shortcut, ok := defaultShortcut(groups[name], state, file); ok {
			shortcuts = append(shortcuts, shortcut)
		}
	}
	return shortcuts, nil
}

// The alias matching the export owns the default only when every sibling is an
// instance of that same locked command. Invocation still validates the selected
// instance and uses its own configuration and grants.
func defaultShortcut(group []CommandShortcut, state *config.Selections, file *pluginlock.File) (CommandShortcut, bool) {
	if len(group) == 1 {
		return group[0], true
	}
	name := group[0].Name
	canonical, found := file.Spec.Packages[name]
	if !found || !slices.Contains(canonical.Exports, pluginlock.Export{Capability: "command", Name: name}) {
		return CommandShortcut{}, false
	}
	var selected CommandShortcut
	for _, candidate := range group {
		entry := file.Spec.Packages[candidate.Alias]
		_, local := state.Packages[candidate.Alias]
		if local || candidate.instanceFlag == "" || !sameLockedCommand(&entry, &canonical, name) {
			return CommandShortcut{}, false
		}
		if candidate.Alias == name {
			selected = candidate
		}
	}
	return selected, selected.Alias != ""
}

func sameLockedCommand(entry, canonical *pluginlock.Entry, name string) bool {
	return entry.Plugin == canonical.Plugin && entry.Source == canonical.Source &&
		entry.IndexDigest == canonical.IndexDigest && entry.Version == canonical.Version &&
		maps.Equal(entry.Platforms, canonical.Platforms) &&
		slices.Contains(entry.Exports, pluginlock.Export{Capability: "command", Name: name})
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
	instanceFlag, _ := export.Metadata["instance_flag"].(string)
	return CommandShortcut{Name: export.Name, Alias: alias, Description: description, instanceFlag: instanceFlag}, true
}
