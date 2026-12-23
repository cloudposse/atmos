package cache

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guard: these tests configure the registry cache location field.
var _ = schema.TerraformCacheConfig{Location: ""}

func TestDefaultExcludedPaths_ContainsKnownSubdirs(t *testing.T) {
	assert.Equal(t, []string{"aws-sso", "azure-device-code", "aws-webflow", "auth", "terraform/registry/tls"}, DefaultExcludedPaths())
}

func TestDefaultExcludedPaths_ReturnsCopy(t *testing.T) {
	got := DefaultExcludedPaths()
	got[0] = "mutated"
	got[len(got)-1] = "mutated"

	again := DefaultExcludedPaths()
	assert.Equal(t, "aws-sso", again[0], "mutating the returned slice must not affect the source list")
	assert.Equal(t, "terraform/registry/tls", again[len(again)-1], "mutating the returned slice must not affect the source list")
}

// atmosConfigWithRegistryLocation returns a configuration whose Terraform
// registry cache lives at location.
func atmosConfigWithRegistryLocation(location string) *schema.AtmosConfiguration {
	ac := &schema.AtmosConfiguration{}
	ac.Components.Terraform.Cache = &schema.TerraformCacheConfig{Enabled: true, Location: location}
	return ac
}

func TestExcludedPaths_DefaultLocation(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()

	// No configuration, no cache block, and an unset location all keep the defaults.
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(nil, root))
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(&schema.AtmosConfiguration{}, root))
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(atmosConfigWithRegistryLocation(""), root))

	// A location set to the default registry root adds no duplicate entry.
	explicitDefault := filepath.Join(root, "terraform", "registry")
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(atmosConfigWithRegistryLocation(explicitDefault), root))
}

func TestExcludedPaths_DefaultLocationUnderOtherCIRoot(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv("ATMOS_XDG_CACHE_HOME", cacheHome)

	tests := []struct {
		name string
		root string
		want string
	}{
		{name: "CI root is the registry root", root: filepath.Join(cacheHome, "atmos", "terraform", "registry"), want: "tls"},
		{name: "CI root contains the Atmos cache root", root: cacheHome, want: "atmos/terraform/registry/tls"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExcludedPaths(nil, tt.root)
			defaults := DefaultExcludedPaths()
			assert.Equal(t, defaults, got[:len(defaults)], "the default entries are kept")
			assert.Contains(t, got[len(defaults):], tt.want)
		})
	}
}

func TestExcludedPaths_SymlinkedLocationAddsResolvedPath(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.MkdirAll(filepath.Join(realDir, "tls"), 0o755))
	link := filepath.Join(root, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	got := ExcludedPaths(atmosConfigWithRegistryLocation(link), root)
	assert.Contains(t, got, "link/tls", "the path as configured is excluded")
	assert.Contains(t, got, "real/tls", "the path the archive walk reaches through the symlink target is excluded")
	assert.NotContains(t, got, "real", "the rest of the registry cache is kept")
}

func TestExcludedPaths_CustomLocationUnderRoot(t *testing.T) {
	root := t.TempDir()

	tests := []struct {
		name     string
		location string
		want     string
	}{
		{name: "registry root is the cache root", location: root, want: "tls"},
		{name: "registry root nested under the cache root", location: filepath.Join(root, "custom", "registry"), want: "custom/registry/tls"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExcludedPaths(atmosConfigWithRegistryLocation(tt.location), root)
			defaults := DefaultExcludedPaths()
			require.Len(t, got, len(defaults)+1)
			assert.Equal(t, defaults, got[:len(defaults)], "the default entries, including terraform/registry/tls, are kept")
			assert.Equal(t, tt.want, got[len(got)-1])
		})
	}
}

func TestExcludedPaths_CustomLocationOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(atmosConfigWithRegistryLocation(outside), root))
	// A registry root that contains the cache root (the TLS dir is a sibling) adds nothing either.
	assert.Equal(t, DefaultExcludedPaths(), ExcludedPaths(atmosConfigWithRegistryLocation(filepath.Dir(root)), root))
}

func TestResolveConfig_ExcludesRelocatedRegistryTLSDir(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()

	ac := atmosConfigWithRegistryLocation(root)
	ac.CI.Cache.Root = root
	cfg, err := ResolveConfig(ac)
	require.NoError(t, err)
	assert.Contains(t, cfg.ExcludedPaths(), "tls")
	assert.Contains(t, cfg.ExcludedPaths(), "terraform/registry/tls")

	// The archive built by the manager leaves the relocated key out.
	for rel, content := range map[string]string{
		filepath.Join("providers", "p.zip"):   "provider",
		filepath.Join("tls", "proxy.pem"):     "cert",
		filepath.Join("tls", "proxy-key.pem"): "key",
	} {
		full := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	cfg.Key = "k1"
	path, _, err := NewManager(newFakeBackend(), cfg).buildArchive()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(path) })

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	names := archiveEntryNames(t, data)
	assert.Contains(t, names, "providers/p.zip")
	assert.NotContains(t, names, "tls")
	assert.NotContains(t, names, "tls/proxy-key.pem")
}

func TestConfig_ExcludedPathsFallsBackToDefaults(t *testing.T) {
	assert.Equal(t, DefaultExcludedPaths(), (&Config{}).ExcludedPaths())
	assert.Equal(t, DefaultExcludedPaths(), (*Config)(nil).ExcludedPaths())

	cfg := &Config{Excludes: []string{"a", "b"}}
	got := cfg.ExcludedPaths()
	assert.Equal(t, []string{"a", "b"}, got)
	got[0] = "mutated"
	assert.Equal(t, "a", cfg.Excludes[0], "the returned slice must be a copy")
}

func TestResolveConfig_RejectsRootInsideRegistryTLSDir(t *testing.T) {
	useTempCacheHome(t)
	registry := filepath.Join(t.TempDir(), "registry")
	require.NoError(t, os.MkdirAll(filepath.Join(registry, "tls", "sub"), 0o755))

	for _, root := range []string{filepath.Join(registry, "tls"), filepath.Join(registry, "tls", "sub")} {
		ac := atmosConfigWithRegistryLocation(registry)
		ac.CI.Cache.Root = root
		_, err := ResolveConfig(ac)
		assert.ErrorIs(t, err, errUtils.ErrCacheRootInExcludedDir, "root %s", root)
	}

	// The registry root itself is a valid CI root; its tls directory is excluded.
	ac := atmosConfigWithRegistryLocation(registry)
	ac.CI.Cache.Root = registry
	cfg, err := ResolveConfig(ac)
	require.NoError(t, err)
	assert.Contains(t, cfg.ExcludedPaths(), "tls")
}

func TestExcludedPaths_UsesOnDiskLetterCase(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "custom", "tls"), 0o755))
	if _, err := os.Stat(filepath.Join(root, "CUSTOM")); err != nil {
		t.Skip("the temp volume is case-sensitive")
	}

	got := ExcludedPaths(atmosConfigWithRegistryLocation(filepath.Join(root, "CUSTOM")), root)
	assert.Contains(t, got, "custom/tls", "the exclusion must match the name the archive walk records")
}

func TestArchive_ExcludesTLSDirCreatedLaterInOtherLetterCase(t *testing.T) {
	useTempCacheHome(t)
	root := t.TempDir()

	// The directory does not exist when the configuration is resolved, so the
	// exclusion keeps the configured spelling.
	ac := atmosConfigWithRegistryLocation(filepath.Join(root, "CUSTOM"))
	ac.CI.Cache.Root = root
	cfg, err := ResolveConfig(ac)
	require.NoError(t, err)
	require.Contains(t, cfg.ExcludedPaths(), "CUSTOM/tls")

	// The proxy later writes its key under another spelling of the same directory.
	for rel, content := range map[string]string{
		filepath.Join("custom", "providers", "p.zip"):   "provider",
		filepath.Join("custom", "tls", "proxy-key.pem"): "key",
	} {
		full := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	cfg.Key = "k1"
	path, _, err := NewManager(newFakeBackend(), cfg).buildArchive()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(path) })

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	names := archiveEntryNames(t, data)
	assert.Contains(t, names, "custom/providers/p.zip", "provider files stay cached")
	assert.NotContains(t, names, "custom/tls/proxy-key.pem")
}

func TestExtractToRoot_SkipsExcludedEntriesInOtherLetterCase(t *testing.T) {
	root := t.TempDir()
	data := writeGzippedTar(t,
		[]*tar.Header{
			{Name: "custom/TLS/proxy-key.pem", Mode: 0o600, Size: 3, Typeflag: tar.TypeReg},
			{Name: "custom/providers/p.zip", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg},
		},
		[][]byte{[]byte("key"), []byte("p")})

	require.NoError(t, extractToRoot(bytes.NewReader(data), root, []string{"custom/tls"}))

	assert.NoFileExists(t, filepath.Join(root, "custom", "TLS", "proxy-key.pem"))
	assert.FileExists(t, filepath.Join(root, "custom", "providers", "p.zip"))
}
