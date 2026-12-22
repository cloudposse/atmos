package ansible

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	cockroacherrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPlaybookIsolatedLegacyMigration(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, source.Provision(t.Context(), params))
	fresh, err := source.InventoryFiles(dir)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"site.yml", "roles/metadata.json"}, fresh)
	require.NoError(t, os.Remove(filepath.Join(dir, sourceFilesManifest)))
	writeCheckoutFile(t, dir, "site.yml", "edited\x00\r\n")
	writeCheckoutFile(t, dir, "nested/import.yml", "authored")
	require.NoError(t, workdir.WriteMetadata(dir, &workdir.WorkdirMetadata{Component: "demo", Stack: "dev", Source: src, SourceVersion: "earlier"}))
	require.Error(t, source.AutoProvisionSource(t.Context(), params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{}))
	require.Error(t, source.Provision(t.Context(), params))
	requirePlaybookBytes(t, dir, "site.yml", "edited\x00\r\n")
	params.Force = true
	require.NoError(t, source.Provision(t.Context(), params))
	migrated, err := source.InventoryFiles(dir)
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
	require.NoError(t, source.Provision(t.Context(), params))
	requirePlaybookBytes(t, backups[0], "site.yml", "edited\x00\r\n")
}

func TestPlaybookWorkdirRefusesAmbiguousOwner(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	params.Force = true
	writeCheckoutFile(t, dir, "untracked.yml", "local")
	require.Error(t, source.Provision(t.Context(), params))
	require.NoDirExists(t, filepath.Join(dir, ".atmos"))
	for _, owner := range []workdir.WorkdirMetadata{
		{Component: "other", Stack: "dev", Source: src},
		{Component: "demo", Stack: "other", Source: src},
		{Component: "demo", Stack: "dev", Source: src, SourceURI: "https://different.example/demo"},
		{Component: "demo", Stack: "dev"},
	} {
		require.NoError(t, workdir.WriteMetadata(dir, &owner))
		require.Error(t, source.Provision(t.Context(), params))
		requirePlaybookBytes(t, dir, "untracked.yml", "local")
		require.NoFileExists(t, filepath.Join(dir, "site.yml"))
	}
}

func TestPlaybookRejectsDownloadedReceipts(t *testing.T) {
	for _, name := range []string{workdirReceipt, sharedReceipt, sourceFilesManifest, workdir.WorkdirMetadataFile, workdirReceipt + ".lock"} {
		params, dir, src := isolatedFixture(t)
		require.NoError(t, source.Provision(t.Context(), params))
		before, err := os.ReadFile(workdir.MetadataPath(dir))
		require.NoError(t, err)
		writeCheckoutFile(t, src, "site.yml", "replacement")
		writeCheckoutFile(t, src, name, "foreign")
		params.Force = true
		require.Error(t, source.Provision(t.Context(), params), name)
		requirePlaybookBytes(t, dir, "site.yml", "new")
		requirePlaybookBytes(t, dir, workdirReceipt, string(before))
		delete(params.ComponentConfig, "provision")
		require.Error(t, source.Provision(t.Context(), params), name)
		require.NoDirExists(t, filepath.Join(params.AtmosConfig.AnsibleDirAbsolutePath, "demo"))
	}
}

func TestPlaybookMarkerFailureLeavesNoCheckout(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, src, "site.yml", "first")
	writeCheckoutFile(t, src, ".atmos", "invalid")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	section := map[string]any{"atmos_stack": "dev", "atmos_component": "demo", "source": src}
	target := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	provision := func() error {
		return source.AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	require.Error(t, provision())
	require.NoDirExists(t, target)
	require.NoError(t, os.Remove(filepath.Join(src, ".atmos")))
	require.NoError(t, provision())
	require.FileExists(t, filepath.Join(target, sharedReceipt))
	require.FileExists(t, filepath.Join(target, "site.yml"))
}

func TestSharedSelectorRejectedBeforePublication(t *testing.T) {
	target, src := legacyCheckout(t)
	parent := filepath.Dir(target.Dir)
	config := &schema.AtmosConfiguration{BasePath: parent, AnsibleDirAbsolutePath: parent}
	before, err := os.ReadFile(filepath.Join(target.Dir, sharedReceipt))
	require.NoError(t, err)
	for _, component := range []string{"demo", "fresh"} {
		section := map[string]any{"atmos_component": component, "atmos_stack": "dev", "source": src + "?custom=never-print-this"}
		params := &source.ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: component, Stack: "dev", Force: true, ComponentConfig: section}
		for _, failure := range []error{
			source.Provision(t.Context(), params),
			source.AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{}),
		} {
			require.ErrorIs(t, failure, errUtils.ErrSourceInvalidSpec)
			require.NotContains(t, failure.Error(), "never-print-this")
		}
	}
	require.NoDirExists(t, filepath.Join(parent, "fresh"))
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
	after, err := os.ReadFile(filepath.Join(target.Dir, sharedReceipt))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.NoFileExists(t, filepath.Join(target.Dir, sourceFilesManifest))
}

func TestMetadataOnlyPull(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, src, "asset.txt", "contents")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	dir := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	writeCheckoutFile(t, dir, ".atmos/note", "keep")
	params := &source.ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", ComponentConfig: map[string]any{"atmos_stack": "dev", "atmos_component": "demo", "source": src}}
	require.NoError(t, source.Provision(t.Context(), params))
	require.FileExists(t, filepath.Join(dir, "asset.txt"), "metadata alone suppressed pull")
	requirePlaybookBytes(t, dir, ".atmos/note", "keep")
}

func TestCheckoutInvocationReplacement(t *testing.T) {
	params, dir, src := isolatedFixture(t)
	defer source.BeginInvocation()()
	run := func() error {
		return source.AutoProvisionSource(t.Context(), params.AtmosConfig, params.ComponentType, params.ComponentConfig, nil, provisioner.OutputWriters{})
	}
	require.NoError(t, run())
	other := t.TempDir()
	writeCheckoutFile(t, other, "site.yml", "replacement")
	section := params.ComponentConfig["source"].(map[string]any)
	section["uri"] = other
	params.Force = true
	require.NoError(t, source.Provision(t.Context(), params))
	section["uri"] = src
	require.NoError(t, run())
	data, err := os.ReadFile(filepath.Join(dir, "site.yml"))
	require.NoError(t, err)
	require.Equal(t, "new", string(data), "invocation reused replaced checkout")
}

func TestPlaybookLegacyForce(t *testing.T) {
	target, src := legacyCheckout(t)
	parent := filepath.Dir(target.Dir)
	config := &schema.AtmosConfiguration{BasePath: parent, AnsibleDirAbsolutePath: parent}
	params := &source.ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", Force: true, ComponentConfig: map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": src}}
	old, err := os.Stat(filepath.Join(target.Dir, "site.yml"))
	require.NoError(t, err)
	require.NoError(t, source.Provision(t.Context(), params))
	requirePlaybookBytes(t, target.Dir, "site.yml", "incoming")
	writeCheckoutFile(t, src, "site.yml", "repeat")
	require.NoError(t, source.Provision(t.Context(), params))
	requirePlaybookBytes(t, target.Dir, "site.yml", "repeat")
	requirePlaybookBytes(t, target.Dir, "local-only", "private")
	inventory, err := source.InventoryFiles(target.Dir)
	require.NoError(t, err)
	require.Equal(t, []string{"site.yml"}, inventory)
	backups, err := filepath.Glob(filepath.Join(parent, ".atmos-source-rollback-*"))
	require.NoError(t, err)
	require.Len(t, backups, 1)
	requirePlaybookBytes(t, backups[0], "site.yml", "edited\x00\r\n")
	saved, err := os.Stat(filepath.Join(backups[0], "site.yml"))
	require.NoError(t, err)
	require.Equal(t, old.Mode().Perm(), saved.Mode().Perm())
}

func legacyCheckout(t *testing.T) (*source.Target, string) {
	t.Helper()
	target := &source.Target{Dir: filepath.Join(t.TempDir(), "demo"), Component: "demo"}
	src := t.TempDir()
	writeCheckoutFile(t, src, "site.yml", "incoming")
	writeCheckoutFile(t, target.Dir, "site.yml", "edited\x00\r\n")
	writeCheckoutFile(t, target.Dir, "local-only", "private")
	require.NoError(t, source.WriteProvenance(target.Dir, &source.Provenance{Component: "demo", Source: src, Version: "old", ProvisionedAt: time.Now()}))
	return target, src
}

func TestPlaybookFilteredCallers(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, src, "site.yml", "first")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	provision := func(stack string, filters []any) error {
		section := map[string]any{"atmos_stack": stack, "atmos_component": "demo", "source": map[string]any{"uri": src, "excluded_paths": filters}}
		return source.AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	require.NoError(t, provision("dev", nil))
	require.NoError(t, provision("prod", []any{}))
	err := provision("prod", []any{"site.yml"})
	require.ErrorIs(t, err, errUtils.ErrSourceProvision)
	require.Contains(t, cockroacherrors.GetAllDetails(err), "Cannot verify the shared checkout against the requested source, version and file filters")
	requirePlaybookBytes(t, filepath.Join(config.AnsibleDirAbsolutePath, "demo"), "site.yml", "first")
}
