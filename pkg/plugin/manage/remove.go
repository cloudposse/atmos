package manage

import (
	"context"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Remove removes a release declaration and lock only after checking configured references.
// Shared immutable cache entries remain available for other projects and rollback.
func (m *Manager) Remove(ctx context.Context, alias string) error {
	defer perf.Track(m.Config, "pluginmanage.Manager.Remove")()

	return m.remove(ctx, alias, removeDeclaration)
}

// RemoveAndPurge removes the project selection before evicting its native release.
// Failed project edits must never discard a previously usable cached release.
func (m *Manager) RemoveAndPurge(ctx context.Context, alias string) error {
	defer perf.Track(m.Config, "pluginmanage.Manager.RemoveAndPurge")()
	return m.remove(ctx, alias, removeAndPurge)
}

// Uninstall evicts the local copy without changing the project selection.
func (m *Manager) Uninstall(ctx context.Context, alias string) error {
	defer perf.Track(m.Config, "pluginmanage.Manager.Uninstall")()
	return m.remove(ctx, alias, cacheOnly)
}

type removalMode int

const (
	removeDeclaration removalMode = iota
	removeAndPurge
	cacheOnly
)

func (m *Manager) remove(ctx context.Context, alias string, mode removalMode) error {
	if !aliasPattern.MatchString(alias) {
		return invalidAlias(alias)
	}
	var removed pluginlock.Entry
	return config.MutateThen(ctx, m.Project, func() ([]config.Change, error) {
		file, entry, err := m.removalTarget(alias, mode)
		if err != nil {
			return nil, err
		}
		if mode == cacheOnly {
			return nil, m.Installer.Cache.Purge(ctx, &entry, m.Installer.Platform)
		}
		if err := m.checkReferences(alias, &entry); err != nil {
			return nil, err
		}
		removed = entry
		declaration, err := m.declarationChange(alias, nil)
		if err != nil {
			return nil, err
		}
		lock, err := stageLock(m.Project, file)
		if err != nil {
			return nil, err
		}
		return []config.Change{declaration, lock}, nil
	}, func() error {
		if mode != removeAndPurge {
			return nil
		}
		if err := m.Installer.Cache.Purge(ctx, &removed, m.Installer.Platform); err != nil {
			return fmt.Errorf("removed plugin %s from the project but could not purge cached release %s: %w", alias, removed.IndexDigest, err)
		}
		return nil
	})
}

func (m *Manager) checkReferences(alias string, entry *pluginlock.Entry) error {
	references := make(map[string]string)
	for name := range m.Config.Auth.Providers {
		provider := m.Config.Auth.Providers[name]
		references["auth.provider:"+provider.Kind] = "auth.providers." + name
	}
	for name := range m.Config.Auth.Identities {
		identity := m.Config.Auth.Identities[name]
		references["auth.identity:"+identity.Kind] = "auth.identities." + name
	}
	for section, settings := range m.Config.Components.Terraform.ConfigurationProviders {
		if !settings.Enabled {
			continue
		}
		provider := settings.Provider
		if provider == "" {
			provider = section
		}
		references[extension.ComponentDiscovery+":"+provider] = "components.terraform." + section
	}
	for _, export := range entry.Exports {
		if path, found := references[export.Capability+":"+export.Name]; found {
			if export.Capability == extension.ComponentDiscovery {
				return errUtils.Build(errUtils.ErrPluginInUse).WithExplanationf("`%s` still uses the `%s` configuration provider.", path, export.Name).WithHintf("Set `%s.enabled` to false before removing the declaration, or use `atmos plugin uninstall %s` to keep automatic installation.", path, alias).Err()
			}
			return fmt.Errorf("%w: %s still uses %s", errUtils.ErrPluginInUse, path, export.Name)
		}
	}
	return nil
}

// activeProfileNote names the active profiles when the loaded configuration retained them.
func activeProfileNote(atmos *schema.AtmosConfiguration) string {
	if len(atmos.ActiveProfiles) == 0 {
		return ""
	}
	return " (active profiles: " + strings.Join(atmos.ActiveProfiles, ", ") + ")"
}

func (m *Manager) removalTarget(alias string, mode removalMode) (*pluginlock.File, pluginlock.Entry, error) {
	if declaration, found := m.Config.Plugins.Packages[alias]; found && config.IsLocal(&declaration) {
		return nil, pluginlock.Entry{}, errUtils.Build(fmt.Errorf("%w: %s runs from plugins.packages.%s.path", errUtils.ErrPluginPathPackage, alias, alias)).
			WithHintf("The path comes from configuration, not from a file `atmos plugin remove` created. Edit the profile or `atmos.yaml` that sets `plugins.packages.%s.path` (%s), or deactivate that profile%s.", alias, config.DisplayPath(declaration.Path), activeProfileNote(m.Config)).
			Err()
	}
	file, err := pluginlock.Load(m.Project)
	if err != nil {
		return nil, pluginlock.Entry{}, err
	}
	entry, found := file.Spec.Packages[alias]
	if !found {
		return nil, pluginlock.Entry{}, errUtils.Build(fmt.Errorf("%w: %s is not in the release lock", errUtils.ErrPluginNotInstalled, alias)).
			WithHint("Run `atmos plugin list` to see declared packages and local path packages.").
			Err()
	}
	delete(file.Spec.Packages, alias)
	if mode != removeDeclaration {
		for other := range file.Spec.Packages {
			if file.Spec.Packages[other].IndexDigest == entry.IndexDigest {
				return nil, pluginlock.Entry{}, errUtils.Build(errUtils.ErrPluginInUse).WithExplanationf("Plugin `%s` still uses this release.", other).WithHint("Use `atmos plugin remove` without `--purge` to keep the shared cache.").Err()
			}
		}
	}
	return file, entry, nil
}
