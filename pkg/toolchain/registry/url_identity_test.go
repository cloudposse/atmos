package registry

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAquaIdentityCacheReplacesSnapshot(t *testing.T) {
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	reg := newURLRegistry("https://example.invalid/source.yaml", "")
	reg.cachePackages([]Tool{
		{RepoOwner: "one", RepoName: "tool", BinaryName: "demo"},
		{RepoOwner: "two", RepoName: "tool", BinaryName: "demo"},
	})
	require.NoError(t, reg.saveIdentities())
	_, _, err := reg.ResolveCachedShortName("demo")
	require.ErrorIs(t, err, ErrInvalidToolSpec)
	reg.indexCache = map[string]*Tool{}
	reg.cachePackages([]Tool{{RepoOwner: "one", RepoName: "new", BinaryName: "replacement"}})
	require.NoError(t, reg.saveIdentities())
	_, _, err = reg.ResolveCachedShortName("demo")
	require.ErrorIs(t, err, ErrToolNotFound)
	o, r, err := reg.ResolveCachedShortName("replacement")
	require.NoError(t, err)
	require.Equal(t, "one/new", o+"/"+r)
	for _, data := range []string{"null", "{", `{"replacement":"invalid"}`} {
		require.NoError(t, os.WriteFile(reg.identityPath(), []byte(data), 0o600))
		_, _, err = reg.ResolveCachedShortName("replacement")
		require.ErrorIs(t, err, ErrCatalogUnavailableOffline)
	}
	_, _, err = newURLRegistry("https://example.invalid/pkgs", "").ResolveCachedShortName("unknown")
	require.ErrorIs(t, err, ErrToolNotFound)
}
