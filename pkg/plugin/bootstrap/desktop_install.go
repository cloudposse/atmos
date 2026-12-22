package bootstrap

import (
	"context"
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/catalog"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/discovery"
	"github.com/cloudposse/atmos/pkg/plugin/manage"
	"github.com/cloudposse/atmos/pkg/schema"
)

const desktopName = config.DesktopName

// An implicit dependency must never follow an arbitrary publisher or registry
// alias. Explicit package declarations use the normal project policy instead.
type catalogPackage struct {
	alias, name, source, catalog, platform string
}

func officialDesktop() *catalogPackage {
	return &catalogPackage{alias: desktopAlias, name: desktopName, source: config.DesktopSource, catalog: config.DefaultCatalog, platform: "darwin/arm64"}
}

func desktopSelection(ctx context.Context, atmos *schema.AtmosConfiguration, platform string, pkg *catalogPackage) (*config.Selections, error) {
	if platform != pkg.platform {
		return nil, fmt.Errorf("%w: 1Password desktop requires %s (running %s). Use Connect or set OP_SERVICE_ACCOUNT_TOKEN", errUtils.ErrPluginUnsupportedPlatform, pkg.platform, platform)
	}
	if _, explicit := atmos.Plugins.Packages[desktopAlias]; explicit {
		return selectedPackages(ctx, atmos, desktopAlias)
	}
	// Keep the declaration in memory. The normal project lock records the
	// digest so a subsequent command can run without querying the catalog.
	selected := *atmos
	selected.Plugins.Packages = map[string]schema.PluginPackage{pkg.alias: {Source: pkg.source, Version: config.DesktopVersion}}
	state, err := readSelections(ctx, &selected)
	if err == nil {
		state, err = selectLockedPackages(ctx, &selected, state, pkg)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot install %s for %s: %w. Check the official catalog and network, configure plugins.packages.%s.path for a local build, or use a Service Account", pkg.name, platform, err, pkg.alias)
	}
	return state, nil
}

func (p *catalogPackage) resolve(ctx context.Context, m *manage.Manager) (*catalog.Version, error) {
	registry, ok := config.EffectiveRegistries(&m.Config.Plugins)[config.DefaultRegistryAlias]
	if !ok || registry.Catalog != p.catalog || len(registry.Repositories) != 0 {
		return nil, fmt.Errorf("%w: enable the default Cloud Posse catalog or declare plugins.packages.%s explicitly", errUtils.ErrPluginInvalidConfig, p.alias)
	}
	entries, err := m.Search(ctx, discovery.Request{Registry: config.DefaultRegistryAlias, Filter: catalog.Filter{Query: p.name}})
	if err != nil {
		return nil, err
	}
	for i := range entries {
		result := &entries[i]
		if result.Name != p.name || result.Source != p.source {
			continue
		}
		entry := result.Entry
		entry.Versions = nil
		for _, v := range result.Versions {
			if v.Compatibility.Compatible() {
				entry.Versions = append(entry.Versions, v)
			}
		}
		return catalog.Select(&entry, m.Config.Plugins.Packages[p.alias].Version, p.platform)
	}
	return nil, fmt.Errorf("%w: %s has no official release in %s", errUtils.ErrPluginNotInstalled, p.name, p.catalog)
}
