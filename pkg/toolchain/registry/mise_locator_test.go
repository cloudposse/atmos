package registry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestMiseLocatorResolvesNamedCatalog(t *testing.T) {
	t.Parallel()
	cfg := &schema.AtmosConfiguration{}
	for i, name := range []string{"primary", "second @ team"} {
		dir := t.TempDir()
		entry := "aliases=['reader']\nbackends=['aqua:lower/demo']"
		if i == 0 {
			entry = "backends=['aqua:higher/demo']"
		}
		require.NoError(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(entry), 0o600))
		cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: name, Type: miseType, Priority: 100 - i, Source: dir})
	}
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "other", Type: "atmos"})
	reg, err := LoadNamedFromConfig(cfg, "second @ team")
	require.NoError(t, err)
	rows, err := reg.Search(t.Context(), "reader", WithLimit(1))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	locator := rows[0].Locator
	require.Equal(t, "mise:second+%40+team/demo", locator)
	for _, selectSource := range []func(*schema.AtmosConfiguration, string, string) (string, *schema.ToolchainRegistry, error){ResolveCatalogSelection, SelectCachedCatalog} {
		id, source, err := selectSource(cfg, locator, "1")
		require.NoError(t, err)
		require.Equal(t, "lower/demo", id)
		require.Equal(t, "second @ team", source.Name)
	}
	id, err := ResolveCatalogName(cfg, "mise:demo", "1")
	require.NoError(t, err)
	require.Equal(t, "higher/demo", id)
	_, err = ResolveCatalogName(cfg, "mise:primary/reader", "1")
	require.ErrorIs(t, err, ErrToolNotFound)
	for _, ref := range []string{"mise:absent/demo", "mise:other/demo"} {
		_, err = ResolveCatalogName(cfg, ref, "1")
		require.ErrorIs(t, err, ErrUnknownRegistry)
	}
	for _, ref := range []string{"mise:/demo", "mise:primary/", "mise:primary/demo/extra", "mise:%/demo", "mise:primary/%"} {
		_, err = ResolveCatalogName(cfg, ref, "1")
		require.ErrorIs(t, err, ErrInvalidToolSpec)
	}
	id, err = ResolveCatalogName(nil, "mise:mise-public/jq", "1")
	require.NoError(t, err)
	require.Equal(t, "jqlang/jq", id)
}

func TestMiseExactSearchBeforePagination(t *testing.T) {
	t.Parallel()
	reg, err := LoadNamedFromConfig(nil, "mise-public")
	require.NoError(t, err)
	composite := NewCompositeRegistry([]PrioritizedRegistry{
		{Name: "partial", Priority: 100, Registry: &searchableMockRegistry{searchResults: []*Tool{{RepoOwner: "partial", RepoName: "gojq"}}}},
		{Name: "mise-public", Priority: 50, Registry: reg},
	})
	for _, source := range []ToolRegistry{reg, composite} {
		matches, err := source.Search(t.Context(), "JQ", WithLimit(1))
		require.NoError(t, err)
		require.Len(t, matches, 1)
		require.Equal(t, "jq", matches[0].Name)
		require.Equal(t, "mise:mise-public/jq", matches[0].Locator)
		next, err := source.Search(t.Context(), "JQ", WithOffset(1), WithLimit(1))
		require.NoError(t, err)
		require.Len(t, next, 1)
		require.NotEqual(t, "jq", next[0].Name)
	}
}

func TestExactSearchAliasesAndStableTies(t *testing.T) {
	t.Parallel()
	alias := &Tool{Name: "first", searchAliases: []string{"jq"}}
	partial := &Tool{Name: "gojq"}
	backend := &Tool{Name: "renamed", RepoName: "jq"}
	native := &Tool{RepoOwner: "org", RepoName: "jq"}
	exact := &Tool{Name: "jq"}
	matches := []*Tool{partial, alias, backend, native, exact}
	require.Equal(t, []*Tool{native, exact, alias, backend, partial}, (SearchConfig{}).RankAndPage(matches, "JQ"))
}

func TestUnnamedMiseHasNoCopyableLocator(t *testing.T) {
	t.Parallel()
	reg := newMiseRegistry(&schema.ToolchainRegistry{})
	rows, err := reg.Search(t.Context(), "jq", WithLimit(1))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "jq", rows[0].Name)
	require.Empty(t, rows[0].Locator)
	require.Equal(t, "aqua:jqlang/jq", rows[0].Backend)
}

func TestUnavailableMiseBackendAllowsUnqualifiedFallback(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "fixture.toml"), []byte("backends=['core:fixture']"), 0o600))
	catalog := schema.ToolchainRegistry{Name: "team", Type: "mise", Source: root, Priority: 300}
	c := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{catalog, {Name: "native", Type: "atmos", Priority: 200, Tools: map[string]any{"vendor/fixture": map[string]any{"type": "http"}}}}}}
	for _, offline := range []bool{false, true} {
		id, _, err := selectCatalog(c, "fixture", "1.0", offline)
		require.NoError(t, err)
		require.Equal(t, "vendor/fixture", id)
		for _, qualified := range []string{"mise:fixture", "mise:team/fixture"} {
			_, _, err := selectCatalog(c, qualified, "1.0", offline)
			require.ErrorIs(t, err, errNoMiseBackend)
			require.ErrorContains(t, err, "core:fixture")
		}
	}
	c.Toolchain.Registries = c.Toolchain.Registries[:1]
	_, _, err := selectCatalog(c, "fixture", "", false)
	require.ErrorIs(t, err, errNoMiseBackend)
	r := newMiseRegistry(&catalog)
	rows, err := r.Search(t.Context(), "fixture")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Empty(t, rows[0].Backend)
	require.Contains(t, rows[0].Unavailable, "core:fixture")
	list, err := r.ListAll(t.Context())
	require.NoError(t, err)
	require.Equal(t, rows, list)
}

func TestMiseShorthandIdentityErrors(t *testing.T) {
	root := t.TempDir()
	source := &schema.ToolchainRegistry{Name: "pins", Type: "mise", Source: root}
	require.NoError(t, os.WriteFile(filepath.Join(root, "demo.toml"), []byte("aliases=['d']\nbackends=['aqua:first/demo']"), 0o600))
	for _, selector := range []string{"mise:pins/demo", "mise:d"} {
		names, err := MiseEntryNames(source, selector)
		require.NoError(t, err)
		require.Equal(t, []string{"demo", "d"}, names)
	}
	_, err := MiseEntryNames(source, "mise:/d")
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	_, err = MiseEntryNames(source, "missing")
	require.ErrorIs(t, err, ErrToolNotFound)
	source.Source = filepath.Join(root, "missing")
	_, err = MiseEntryNames(source, "demo")
	require.Error(t, err)
}
