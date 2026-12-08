package aqua

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

func TestRegistryBaseURL_Default(t *testing.T) {
	t.Setenv("ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL", "")

	assert.Equal(t, "https://raw.githubusercontent.com/aquaproj/aqua-registry/main", RegistryBaseURL())
}

func TestRegistryBaseURL_Override(t *testing.T) {
	t.Setenv("ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL", "https://mirror.corp.example.com/aqua-registry/")

	assert.Equal(t, "https://mirror.corp.example.com/aqua-registry", RegistryBaseURL())
}

func TestConfiguredOfficialBrowseSourceUsesPinnedRecipes(t *testing.T) {
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	cfg := &schema.AtmosConfiguration{}
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{
		Name: "upstream", Type: "aqua", Source: "https://github.com/aquaproj/aqua-registry/tree/main/pkgs", Ref: "v1",
	}}
	source, err := registry.LoadNamedFromConfig(cfg, "upstream")
	require.NoError(t, err)
	ar := source.(*AquaRegistry)
	ar.cache.baseDir = t.TempDir()
	require.Equal(t, "https://raw.githubusercontent.com/aquaproj/aqua-registry/v1", ar.registryBaseURL)
	const index = `packages:
  - type: http
    name: kubernetes/kubernetes/kubectl
    repo_owner: kubernetes
    repo_name: kubernetes
    aliases: [{ name: kubernetes/kubectl }]
`
	const recipe = `packages:
  - type: http
    name: kubernetes/kubernetes/kubectl
    version_constraint: 'false'
    version_overrides:
      - version_constraint: 'true'
        url: https://example.org/kubectl-v1
        checksum:
          type: http
          url: https://example.org/checksum
          algorithm: sha256
        cosign:
          signature:
            url: https://example.org/signature
`
	ar.client = fixtureClient{
		ar.registryBaseURL + "/registry.yaml":                                    index,
		ar.registryBaseURL + "/pkgs/kubernetes/kubernetes/kubectl/registry.yaml": recipe,
	}
	var lookups sync.WaitGroup
	for range 6 {
		lookups.Go(func() {
			tool, err := ar.GetToolWithVersion("kubernetes", "kubectl", "1.31.3")
			if assert.NoError(t, err) {
				assert.Equal(t, "https://example.org/kubectl-v1", tool.Asset)
				assert.Equal(t, "https://example.org/checksum", tool.Checksum.URL)
				assert.Equal(t, "https://example.org/signature", tool.Cosign.Signature.URL)
			}
		})
	}
	lookups.Wait()
	// The shared package cache must contain a complete recipe.
	ar.client = fixtureClient{}
	cached, err := ar.GetTool("kubernetes", "kubectl")
	require.NoError(t, err)
	require.Equal(t, "kubectl", cached.Name)
	// Expiry triggers online refreshes but retains the last known identity offline.
	require.NoError(t, ar.cacheStore.Set(t.Context(), indexCacheKey, []byte(index), -time.Minute))
	id, provider, err := registry.SelectCachedCatalog(cfg, "kubectl", "1.31.3")
	require.NoError(t, err)
	require.Equal(t, "kubernetes/kubectl", id)
	require.Equal(t, "upstream", provider.Name)
	cfg.Toolchain.Registries[0].Ref = "v2"
	_, _, err = registry.SelectCachedCatalog(cfg, "kubectl", "1.31.3")
	require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
	other, err := registry.LoadNamedFromConfig(cfg, "upstream")
	require.NoError(t, err)
	_, _, err = other.(*AquaRegistry).ResolveCachedShortName("kubectl")
	require.ErrorIs(t, err, registry.ErrCatalogUnavailableOffline)
}

type fixtureClient map[string]string

func (c fixtureClient) Do(req *http.Request) (*http.Response, error) {
	body, ok := c[req.URL.String()]
	code := http.StatusOK
	if !ok {
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}
