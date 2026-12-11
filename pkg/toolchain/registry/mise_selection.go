package registry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// ResolveCatalogName resolves project shorthands in configured priority order.
// Qualified mise names also work against the bundled snapshot without configuration.
func ResolveCatalogName(cfg *schema.AtmosConfiguration, name, version string) (string, error) {
	defer perf.Track(nil, "registry.ResolveCatalogName")()
	id, _, err := ResolveCatalogSelection(cfg, name, version)
	return id, err
}

// ResolveCatalogSelection retains the registry that supplied the shorthand.
func ResolveCatalogSelection(cfg *schema.AtmosConfiguration, name, version string) (string, *schema.ToolchainRegistry, error) {
	defer perf.Track(nil, "registry.ResolveCatalogSelection")()
	return selectCatalog(cfg, name, version, false)
}

// SelectCachedCatalog resolves shorthands using only locally available registry metadata.
func SelectCachedCatalog(cfg *schema.AtmosConfiguration, name, version string) (string, *schema.ToolchainRegistry, error) {
	defer perf.Track(nil, "registry.SelectCachedCatalog")()
	return selectCatalog(cfg, name, version, true)
}

func selectCatalog(cfg *schema.AtmosConfiguration, name, version string, offline bool) (string, *schema.ToolchainRegistry, error) {
	short, qualified := strings.CutPrefix(name, misePrefix)
	if qualified && strings.Contains(short, "/") {
		return selectNamedMise(cfg, short, version, offline)
	}
	return selectPrioritizedCatalog(cfg, short, version, qualified, offline)
}

func selectPrioritizedCatalog(cfg *schema.AtmosConfiguration, short, version string, qualified, offline bool) (string, *schema.ToolchainRegistry, error) {
	builtinID, err := builtinCatalogID(short, qualified)
	if err != nil {
		return "", nil, err
	}
	sources := prioritizedCatalogs(cfg)
	hasMise := false
	var unsupported error
	for _, source := range sources {
		if builtinID != "" && source.Priority <= BuiltinAtmosRegistryPriority {
			return builtinID, nil, nil
		}
		hasMise = hasMise || source.Type == miseType
		id, provider, err := lookupCatalogSource(&source, short, version, qualified, offline)
		if !qualified && errors.Is(err, errNoMiseBackend) {
			unsupported = cmp.Or(unsupported, err)
			continue
		}
		if !errors.Is(err, ErrToolNotFound) {
			return id, provider, err
		}
	}
	if builtinID != "" {
		return builtinID, nil, nil
	}
	return catalogFallback(short, version, qualified, hasMise, unsupported)
}

func catalogFallback(short, version string, qualified, hasMise bool, unsupported error) (string, *schema.ToolchainRegistry, error) {
	if !qualified {
		return "", nil, cmp.Or(unsupported, ErrToolNotFound)
	}
	if !hasMise {
		source := defaultMiseConfig()
		id, err := newMiseRegistry(&source).resolve(short, version)
		return id, &source, err
	}
	return "", nil, fmt.Errorf("unknown mise shorthand %q: %w", short, ErrToolNotFound)
}

func prioritizedCatalogs(cfg *schema.AtmosConfiguration) []schema.ToolchainRegistry {
	if cfg == nil {
		return nil
	}
	sources := slices.Clone(cfg.Toolchain.Registries)
	slices.SortStableFunc(sources, func(a, b schema.ToolchainRegistry) int { return cmp.Compare(b.Priority, a.Priority) })
	return sources
}

func builtinCatalogID(short string, qualified bool) (string, error) {
	if qualified || builtinAtmosFactory == nil {
		return "", nil
	}
	builtin, err := builtinAtmosFactory()
	if err != nil {
		return "", err
	}
	tools, err := builtin.ListAll(context.Background())
	if err != nil {
		return "", err
	}
	for _, tool := range tools {
		if tool.RepoName == short {
			return tool.RepoOwner + "/" + tool.RepoName, nil
		}
	}
	return "", nil
}

func lookupCatalogSource(source *schema.ToolchainRegistry, short, version string, qualified, offline bool) (string, *schema.ToolchainRegistry, error) {
	switch {
	case source.Type == miseType:
		reg := newMiseRegistry(source)
		if offline {
			reg.load = func() (*miseCatalog, error) { return readMiseSource(source, true) }
		}
		id, err := reg.resolve(short, version)
		return id, source, err
	case !qualified && source.Type == "atmos":
		for _, id := range slices.Sorted(maps.Keys(source.Tools)) {
			if path.Base(id) == short {
				return id, nil, nil
			}
		}
	case !qualified && source.Type == "aqua":
		id, err := aquaCatalogID(source, short, offline)
		if err != nil {
			return "", nil, err
		}
		return id, source, nil
	}
	return "", nil, ErrToolNotFound
}

func aquaCatalogID(source *schema.ToolchainRegistry, short string, offline bool) (string, error) {
	reg, err := createRegistry(source)
	if err != nil {
		return "", err
	}
	finder, ok := reg.(interface {
		ResolveShortName(string) (string, string, error)
	})
	if !ok {
		return "", ErrToolNotFound
	}
	resolve := finder.ResolveShortName
	if offline {
		cached, ok := reg.(interface {
			ResolveCachedShortName(string) (string, string, error)
		})
		if !ok {
			return "", ErrCatalogUnavailableOffline
		}
		resolve = cached.ResolveCachedShortName
	}
	owner, repo, err := resolve(short)
	if err != nil {
		return "", err
	}
	return owner + "/" + repo, nil
}
