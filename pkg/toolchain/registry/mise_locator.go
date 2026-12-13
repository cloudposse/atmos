package registry

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// IsNamedMiseLocator identifies the reserved mise:<registry>/<shorthand> form.
func IsNamedMiseLocator(name string) bool {
	defer perf.Track(nil, "registry.IsNamedMiseLocator")()
	return strings.HasPrefix(name, misePrefix) && strings.Contains(name, "/")
}

// Separate named catalogs from canonical owner/repo IDs with the mise: prefix.
// Escape each component so names with whitespace or @ also survive .tool-versions.
func miseLocator(catalog, short string) string {
	if catalog == "" {
		return ""
	}
	return misePrefix + url.QueryEscape(catalog) + "/" + url.QueryEscape(short)
}

func parseNamedMise(locator string) (string, string, error) {
	rawCatalog, rawShort, _ := strings.Cut(locator, "/")
	catalog, catalogErr := url.QueryUnescape(rawCatalog)
	short, shortErr := url.QueryUnescape(rawShort)
	if catalog == "" || short == "" || strings.Contains(rawShort, "/") || catalogErr != nil || shortErr != nil {
		return "", "", fmt.Errorf("%w: expected mise:<registry>/<shorthand>, got %q", ErrInvalidToolSpec, misePrefix+locator)
	}
	return catalog, short, nil
}

func selectNamedMise(cfg *schema.AtmosConfiguration, locator, version string, offline bool) (string, *schema.ToolchainRegistry, error) {
	catalog, short, err := parseNamedMise(locator)
	if err != nil {
		return "", nil, err
	}
	source := findConfiguredRegistry(cfg, catalog)
	if source == nil && (catalog == defaultMiseName || catalog == miseType) {
		fallback := defaultMiseConfig()
		source = &fallback
	}
	if source == nil || source.Type != miseType {
		return "", nil, fmt.Errorf("%w: no mise registry named %q", ErrUnknownRegistry, catalog)
	}
	id, provider, err := lookupCatalogSource(source, short, version, true, offline)
	if errors.Is(err, ErrToolNotFound) {
		return "", nil, fmt.Errorf("%w: unknown shorthand %q in mise registry %q", err, short, catalog)
	}
	return id, provider, err
}

// MiseEntryNames identifies the equivalent canonical shorthand and aliases in this catalog.
func MiseEntryNames(source *schema.ToolchainRegistry, name string) ([]string, error) {
	defer perf.Track(nil, "registry.MiseEntryNames")()
	short, err := MiseShorthand(name)
	if err != nil {
		return nil, err
	}
	catalog, err := loadMiseSource(source)
	if err != nil {
		return nil, err
	}
	entry, ok := catalog.entries[short]
	if !ok {
		short = catalog.aliases[short]
		entry, ok = catalog.entries[short]
	}
	if !ok {
		return nil, ErrToolNotFound
	}
	return append([]string{short}, entry.Aliases...), nil
}

// MiseShorthand removes qualification from a recognized mise locator.
func MiseShorthand(name string) (string, error) {
	defer perf.Track(nil, "registry.MiseShorthand")()
	if IsNamedMiseLocator(name) {
		_, short, err := parseNamedMise(strings.TrimPrefix(name, misePrefix))
		return short, err
	}
	return strings.TrimPrefix(name, misePrefix), nil
}
