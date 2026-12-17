package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

func isolatedFixture(t *testing.T) (*ProvisionParams, string, string) {
	t.Helper()
	base, src := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "site.yml", "new")
	refreshWrite(t, src, "roles/metadata.json", "ordinary")
	refreshWrite(t, src, "omit.yml", "filtered")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": map[string]any{"uri": src, "excluded_paths": []any{"omit.yml"}}, "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	params := &ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", ComponentConfig: section}
	target, err := ResolveTarget(config, cfg.AnsibleComponentType, "demo", section)
	require.NoError(t, err)
	require.True(t, target.IsWorkdir)
	return params, target.Dir, src
}

func TestPlaybookIsolatedLegacyMigration(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, Provision(t.Context(), params))
	fresh, err := readSourceInventory(dir)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"site.yml", "roles/metadata.json"}, fresh.Files)
	require.NoError(t, os.Remove(filepath.Join(dir, sourceFilesManifest)))
	refreshWrite(t, dir, "site.yml", "edited\x00\r\n")
	refreshWrite(t, dir, "nested/import.yml", "authored")
	require.NoError(t, writeWorkdirMetadata(dir, "demo", "dev", &schema.VendorComponentSource{Uri: src, Version: "earlier"}))
	require.Error(t, AutoProvisionSource(t.Context(), params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{}))
	require.Error(t, Provision(t.Context(), params))
	requirePlaybookBytes(t, dir, "site.yml", "edited\x00\r\n")
	params.Force = true
	require.NoError(t, Provision(t.Context(), params))
	migrated, err := readSourceInventory(dir)
	require.NoError(t, err)
	require.Equal(t, fresh, migrated)
	requirePlaybookBytes(t, dir, "site.yml", "new")
	requirePlaybookBytes(t, dir, "roles/metadata.json", "ordinary")
	require.NoFileExists(t, filepath.Join(dir, "nested", "import.yml"))
	require.NoFileExists(t, filepath.Join(dir, "omit.yml"))
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(dir), ".atmos-ansible-backup-*", "checkout"))
	require.NoError(t, err)
	require.Len(t, backups, 1)
	requirePlaybookBytes(t, backups[0], "site.yml", "edited\x00\r\n")
	requirePlaybookBytes(t, backups[0], "nested/import.yml", "authored")
	require.NoError(t, Provision(t.Context(), params))
	requirePlaybookBytes(t, backups[0], "site.yml", "edited\x00\r\n")
}

func TestPlaybookWorkdirRefusesAmbiguousOwner(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	params.Force = true
	refreshWrite(t, dir, "untracked.yml", "local")
	require.Error(t, Provision(t.Context(), params))
	require.NoDirExists(t, filepath.Join(dir, ".atmos"))
	for _, owner := range []workdir.WorkdirMetadata{
		{Component: "other", Stack: "dev", Source: src},
		{Component: "demo", Stack: "other", Source: src},
		{Component: "demo", Stack: "dev", Source: src, SourceURI: "https://different.example/demo"},
		{Component: "demo", Stack: "dev"},
	} {
		require.NoError(t, workdir.WriteMetadata(dir, &owner))
		require.Error(t, Provision(t.Context(), params))
		requirePlaybookBytes(t, dir, "untracked.yml", "local")
		require.NoFileExists(t, filepath.Join(dir, "site.yml"))
	}
}

func TestPlaybookRejectsDownloadedReceipts(t *testing.T) {
	for _, name := range []string{workdirReceipt, sharedReceipt, sourceFilesManifest, workdir.WorkdirMetadataFile, workdirReceipt + ".lock"} {
		params, dir, src := isolatedFixture(t)
		require.NoError(t, Provision(t.Context(), params))
		before, err := os.ReadFile(workdir.MetadataPath(dir))
		require.NoError(t, err)
		refreshWrite(t, src, "site.yml", "replacement")
		refreshWrite(t, src, name, "foreign")
		params.Force = true
		require.Error(t, Provision(t.Context(), params), name)
		requirePlaybookBytes(t, dir, "site.yml", "new")
		requirePlaybookBytes(t, dir, workdirReceipt, string(before))
		delete(params.ComponentConfig, "provision")
		require.Error(t, Provision(t.Context(), params), name)
		require.NoDirExists(t, filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo"))
	}
}

func TestPlaybookIsolatedInstallRollback(t *testing.T) {
	root := t.TempDir()
	p := sourcePublication{stage: filepath.Join(root, "stage"), target: filepath.Join(root, "live")}
	refreshWrite(t, p.target, "site.yml", "old")
	refreshWrite(t, p.stage, "site.yml", "new")
	p.rename = func(from, to string) error {
		if from == p.stage {
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	require.ErrorIs(t, p.replaceLegacyWorkdir(t.Context()), os.ErrPermission)
	requirePlaybookBytes(t, p.target, "site.yml", "old")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, os.Remove(filepath.Join(p.stage, sourceFilesManifest)))
	require.ErrorIs(t, p.replaceLegacyWorkdir(ctx), context.Canceled)
	requirePlaybookBytes(t, p.target, "site.yml", "old")
}
