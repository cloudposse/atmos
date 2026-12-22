package bootstrap

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestMigrationManifest(t *testing.T) {
	binding := extension.Binding{Name: "sites", Metadata: map[string]any{"description": "Inventory static sites"}}
	require.NoError(t, validateMigration(binding))
	binding.Metadata["adapter"] = "../unexpected"
	require.ErrorIs(t, validateMigration(binding), errUtils.ErrPluginInvalidConfig)
	delete(binding.Metadata, "adapter")
	binding.Metadata["credentials"] = []string{"admin"}
	require.ErrorIs(t, validateMigration(binding), errUtils.ErrPluginInvalidConfig)
	registry, err := Descriptors()
	require.NoError(t, err)
	descriptor, ok := registry.Get(protocol.Capability)
	require.True(t, ok)
	require.Equal(t, uint32(protocol.Version), descriptor.Version)
}

func TestMigrationSourceCollision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)

	dir, err := filepath.Abs("../../../plugins/hcp")
	require.NoError(t, err)
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	cfg.Plugins.Packages = map[string]schema.PluginPackage{"one": {Path: dir}, "two": {Path: dir}}
	_, err = MigrationSources(t.Context(), cfg)
	require.ErrorIs(t, err, errUtils.ErrDuplicatePluginExtension)
	disabled := false
	cfg.Plugins.Packages["two"] = schema.PluginPackage{Path: dir, Enabled: &disabled}
	sources, err := MigrationSources(t.Context(), cfg)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	require.Equal(t, "hcp", sources[0].Name)
	require.Equal(t, "terraform", sources[0].Adapter)
	_, err = sources[0].Evidence(t.Context(), cfg, "", EvidenceRequest{Adapter: "other", Organization: "org", Selection: struct{}{}})
	require.ErrorIs(t, err, ErrDiscovery)
}

func TestMigrationStreamBounds(t *testing.T) {
	b := inventoryBuffer{limit: protocol.MaxEvidenceSize}
	chunk := make([]byte, 64<<10)
	for range protocol.MaxEvidenceSize / len(chunk) {
		n, err := b.Write(chunk)
		require.NoError(t, err)
		require.Equal(t, len(chunk), n)
	}
	n, err := b.Write([]byte{1})
	require.Error(t, err)
	require.Zero(t, n)
}
