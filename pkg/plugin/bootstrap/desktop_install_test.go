package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosoci "github.com/cloudposse/atmos/pkg/oci"
	"github.com/cloudposse/atmos/pkg/plugin/catalog"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	pluginoci "github.com/cloudposse/atmos/pkg/plugin/oci"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
	"github.com/cloudposse/atmos/pkg/store/providers"
)

const desktopFixtureManifest = `apiVersion: atmos/v1
kind: AtmosPluginConfig
metadata:
  name: cloudposse/auth-onepassword
  version: 0.1.0
spec:
  runtime: {type: native, protocol: 1, executable: bin/plugin}
  compatibility: {protocol: ">=1 <2"}
  platforms:
    PLATFORM: {executable: bin/plugin}
  capabilities:
    auth:
      providers:
        onepassword/desktop:
          schema: schemas/config.json
          credentials: [secret-values/v1]
`

// Only the index digest is usable. The fixture's tag is deliberately unrelated
// to the catalog version, so a fallback to unverified tag selection fails.
func desktopFixture(t *testing.T) (*schema.AtmosConfiguration, *catalogPackage, *atomic.Int64) {
	t.Helper()
	cfg, requests := automaticFixture(t, desktopFixtureManifest)
	pkg := officialDesktop()
	pkg.platform = install.CurrentPlatform()
	pkg.source = cfg.Plugins.Packages["fixture"].Source
	pkg.catalog = strings.TrimSuffix(pkg.source, "/plugin") + "/catalog:stable"
	cfg.Plugins.Packages = nil
	cfg.Plugins.Registries = map[string]schema.PluginRegistry{config.DefaultRegistryAlias: {Catalog: pkg.catalog}}
	client := atmosoci.NewClient(nil)
	ref, err := name.NewTag(strings.TrimPrefix(pkg.source, "oci://") + ":1.0.0")
	require.NoError(t, err)
	descriptor, err := client.Get(t.Context(), ref)
	require.NoError(t, err)
	index, err := descriptor.ImageIndex()
	require.NoError(t, err)
	release, err := pluginoci.Inspect(index, descriptor.Digest.String())
	require.NoError(t, err)
	file := catalog.New("synthetic")
	descriptors, err := Descriptors()
	require.NoError(t, err)
	require.NoError(t, catalog.Add(file, pkg.source, release, descriptors))
	entry := &file.Spec.Entries[0]
	newer := entry.Versions[0]
	newer.Version = "0.1.2"
	newer.Compatibility.Protocol = ">=2"
	yanked := entry.Versions[0]
	yanked.Version = "0.1.1"
	yanked.Yanked = &catalog.Yanked{Reason: "synthetic"}
	entry.Versions = append(entry.Versions, newer, yanked)
	require.NoError(t, catalog.Publish(t.Context(), client, pkg.catalog, file, ""))
	requests.Store(0)
	return cfg, pkg, requests
}

func TestDesktopFirstUseAndOfflineReuse(t *testing.T) {
	cfg, pkg, requests := desktopFixture(t)
	project := cfg.BasePathConfigDir
	lock := pluginlock.Path(project)
	require.NoFileExists(t, lock)
	require.Empty(t, dirEntries(t, cfg.Plugins.CacheDir))
	state, err := desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.NoError(t, err)
	require.Positive(t, requests.Load())
	require.Nil(t, cfg.Plugins.Packages)
	original, err := os.ReadFile(filepath.Join(project, "atmos.yaml"))
	require.NoError(t, err)
	require.Equal(t, "# preserve project configuration\n", string(original))
	file, err := pluginlock.Load(project)
	require.NoError(t, err)
	entry := file.Spec.Packages[desktopAlias]
	require.Equal(t, desktopName, entry.Plugin)
	require.Equal(t, "0.1.0", entry.Version)
	require.Equal(t, pkg.source, entry.Source)
	require.FileExists(t, filepath.Join(state.Packages[desktopAlias].Path, entry.Runtime.Executable))
	before, err := os.ReadFile(lock)
	require.NoError(t, err)
	requests.Store(0)
	cfg.Plugins.Policy.Offline = true
	again, err := desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.NoError(t, err)
	require.Equal(t, state, again)
	require.Zero(t, requests.Load())
	cfg.Plugins.Policy.Offline = false
	cfg.Plugins.CacheDir = t.TempDir()
	_, err = desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.NoError(t, err)
	require.Positive(t, requests.Load())
	after, err := os.ReadFile(lock)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestDesktopDiscoveryBoundaries(t *testing.T) {
	cfg, pkg, requests := desktopFixture(t)
	_, err := desktopSelection(t.Context(), cfg, "unsupported/arch", pkg)
	require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedPlatform)
	require.ErrorContains(t, err, "OP_SERVICE_ACCOUNT_TOKEN")
	_, err = desktopSelection(t.Context(), cfg, officialDesktop().platform, officialDesktop())
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	require.Zero(t, requests.Load())
	require.NoFileExists(t, pluginlock.Path(cfg.BasePathConfigDir))
	pkg.source += "-untrusted"
	_, err = desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.ErrorIs(t, err, errUtils.ErrPluginNotInstalled)
	require.ErrorContains(t, err, "plugins.packages.onepassword-desktop.path")
	require.NoFileExists(t, pluginlock.Path(cfg.BasePathConfigDir))
}

func dirEntries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	return entries
}

func TestDesktopFirstUseRequiresPublisherPolicy(t *testing.T) {
	cfg, pkg, requests := desktopFixture(t)
	cfg.Plugins.Policy.RequireSignature = true
	cfg.Plugins.Policy.TrustedPublishers = []schema.PluginPublisher{{Publisher: "cloudposse", Identity: "builder@example.com", Issuer: "https://issuer.example.com"}}
	_, err := desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.ErrorIs(t, err, errUtils.ErrPluginSignatureInvalid)
	require.Positive(t, requests.Load())
	require.NoFileExists(t, pluginlock.Path(cfg.BasePathConfigDir))
	require.True(t, install.ReleaseSignatureRequired(&schema.PluginPolicy{}, config.DesktopSource))
}

func TestDesktopFirstUseHonorsCIAndDisabledPackage(t *testing.T) {
	cfg, pkg, requests := desktopFixture(t)
	original := inCI
	t.Cleanup(func() { inCI = original })
	inCI = func() bool { return true }
	_, err := desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.ErrorIs(t, err, errUtils.ErrPluginUnlockedInCI)
	require.Zero(t, requests.Load())
	off := false
	cfg.Plugins.Packages = map[string]schema.PluginPackage{desktopAlias: {Enabled: &off}}
	cleanup, err := Prepare(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	backend, err := providers.NewOnePasswordStore(&providers.OnePasswordStoreOptions{Mode: "desktop-app"})
	require.NoError(t, err)
	_, err = backend.GetKey("op://demo/example/password")
	require.ErrorIs(t, err, store.ErrOnePasswordNoAuth)
	require.ErrorContains(t, err, "plugins.packages.onepassword-desktop.enabled")
	require.Zero(t, requests.Load())
	require.NoFileExists(t, pluginlock.Path(cfg.BasePathConfigDir))
}

func TestDesktopCorruptCacheRepair(t *testing.T) {
	cfg, pkg, requests := desktopFixture(t)
	state, err := desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.NoError(t, err)
	path := filepath.Join(state.Packages[desktopAlias].Path, "bin", "plugin")
	require.NoError(t, os.Chmod(path, 0o700))
	require.NoError(t, os.WriteFile(path, []byte("corrupt"), 0o700))
	requests.Store(0)
	cfg.Plugins.Policy.Offline = true
	_, err = desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.ErrorIs(t, err, errUtils.ErrPluginCacheCorrupt)
	require.Contains(t, errUtils.Format(err, errUtils.DefaultFormatterConfig()), "Retry the lookup online outside CI")
	require.Zero(t, requests.Load())
	cfg.Plugins.Policy.Offline = false
	_, err = desktopSelection(t.Context(), cfg, pkg.platform, pkg)
	require.NoError(t, err)
	require.Positive(t, requests.Load())
}
