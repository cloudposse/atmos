package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
)

func TestPurgePreservesOtherPlatformsAndVariants(t *testing.T) {
	cache, err := NewCache(t.TempDir())
	require.NoError(t, err)
	entry := &pluginlock.Entry{IndexDigest: digest.FromString("release").String(), Platforms: map[string]string{"linux/amd64": "native"}}
	path, err := cache.location(entry.IndexDigest, "linux/amd64")
	require.NoError(t, err)
	for _, name := range []string{"payload", "oci", "v3/payload", "../arm64/payload"} {
		require.NoError(t, os.MkdirAll(filepath.Join(path, name), 0o700))
	}
	require.NoError(t, os.WriteFile(filepath.Join(path, "signatures.json"), []byte("test"), 0o600))
	for range 2 {
		require.NoError(t, cache.Purge(t.Context(), entry, "linux/amd64"))
	}
	require.NoDirExists(t, filepath.Join(path, "payload"))
	require.NoDirExists(t, filepath.Join(path, "oci"))
	require.NoFileExists(t, filepath.Join(path, "signatures.json"))
	require.DirExists(t, filepath.Join(path, "v3", "payload"))
	require.DirExists(t, filepath.Join(path, "..", "arm64", "payload"))
}

func TestPurgeRejectsRedirectedCache(t *testing.T) {
	cache, err := NewCache(t.TempDir())
	require.NoError(t, err)
	entry := &pluginlock.Entry{IndexDigest: digest.FromString("release").String(), Platforms: map[string]string{"linux/amd64": "native"}}
	path, err := cache.location(entry.IndexDigest, "linux/amd64")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	other := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(other, "payload"), 0o700))
	if err := os.Symlink(other, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.ErrorIs(t, cache.Purge(t.Context(), entry, "linux/amd64"), errUtils.ErrPluginCacheCorrupt)
	require.DirExists(t, filepath.Join(other, "payload"))
}

func TestPurgeRestoresBaseWithoutQuarantiningVariant(t *testing.T) {
	service, release, _ := installFixture(t)
	cache := service.Cache
	platform := CurrentPlatform()
	entry := lockedEntry(release)
	payload, err := cache.Store(t.Context(), release, platform, service.Descriptors)
	require.NoError(t, err)
	variant := filepath.Join(filepath.Dir(payload), "v3", "payload")
	require.NoError(t, os.MkdirAll(variant, 0o700))
	sentinel := filepath.Join(variant, "plugin")
	require.NoError(t, os.WriteFile(sentinel, []byte("variant"), 0o600))
	for range 2 {
		require.NoError(t, cache.Purge(t.Context(), entry, platform))
		_, err = cache.Installed(entry, platform)
		require.ErrorIs(t, err, errUtils.ErrPluginNotInstalled)
		require.NotErrorIs(t, err, errUtils.ErrPluginCacheCorrupt)
	}
	_, err = cache.Store(t.Context(), release, platform, service.Descriptors)
	require.NoError(t, err)
	restored, err := cache.Installed(entry, platform)
	require.NoError(t, err)
	require.Equal(t, payload, restored)
	require.Empty(t, quarantines(t, payload))
	data, err := os.ReadFile(sentinel)
	require.NoError(t, err)
	require.Equal(t, "variant", string(data))
	require.NoError(t, os.RemoveAll(filepath.Join(filepath.Dir(payload), ociDirectory)))
	_, err = cache.Installed(entry, platform)
	require.ErrorIs(t, err, errUtils.ErrPluginCacheCorrupt)
}
