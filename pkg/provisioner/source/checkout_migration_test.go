package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func legacyCheckout(t *testing.T) (*Target, string) {
	t.Helper()
	target := &Target{policy: verifiedCheckout, Dir: filepath.Join(t.TempDir(), "demo"), Component: "demo"}
	src := t.TempDir()
	refreshWrite(t, src, "site.yml", "incoming")
	refreshWrite(t, target.Dir, "site.yml", "edited\x00\r\n")
	refreshWrite(t, target.Dir, "local-only", "private")
	require.NoError(t, WriteProvenance(target.Dir, &Provenance{Component: "demo", Source: src, Version: "old", ProvisionedAt: time.Now()}))
	return target, src
}

func requirePlaybookBytes(t *testing.T, dir, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	require.Equal(t, []byte(want), data)
}

func TestPlaybookLegacyForce(t *testing.T) {
	target, src := legacyCheckout(t)
	parent := filepath.Dir(target.Dir)
	config := &schema.AtmosConfiguration{BasePath: parent, AnsibleDirAbsolutePath: parent}
	params := &ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: "demo", Stack: "dev", Force: true, ComponentConfig: map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": src}}
	old, err := os.Stat(filepath.Join(target.Dir, "site.yml"))
	require.NoError(t, err)
	require.NoError(t, Provision(t.Context(), params))
	requirePlaybookBytes(t, target.Dir, "site.yml", "incoming")
	refreshWrite(t, src, "site.yml", "repeat")
	require.NoError(t, Provision(t.Context(), params))
	requirePlaybookBytes(t, target.Dir, "site.yml", "repeat")
	requirePlaybookBytes(t, target.Dir, "local-only", "private")
	inventory, err := readSourceInventory(target.Dir)
	require.NoError(t, err)
	require.Equal(t, []string{"site.yml"}, inventory.Files)
	backups, err := filepath.Glob(filepath.Join(parent, ".atmos-source-rollback-*"))
	require.NoError(t, err)
	require.Len(t, backups, 1)
	requirePlaybookBytes(t, backups[0], "site.yml", "edited\x00\r\n")
	saved, err := os.Stat(filepath.Join(backups[0], "site.yml"))
	require.NoError(t, err)
	require.Equal(t, old.Mode().Perm(), saved.Mode().Perm())
}

func TestPlaybookLegacyFailure(t *testing.T) {
	for _, fail := range []string{"backup", "receipt"} {
		target, stage := legacyCheckout(t)
		require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage}))
		p := sourcePublication{stage: stage, target: target.Dir, rename: func(from, to string) error {
			if fail == "backup" && from == filepath.Join(target.Dir, "site.yml") {
				return os.ErrPermission
			}
			if fail == "receipt" && to == filepath.Join(target.Dir, sourceFilesManifest) {
				return os.ErrPermission
			}
			return os.Rename(from, to)
		}}
		require.ErrorIs(t, p.refresh(t.Context(), nil, target), os.ErrPermission)
		requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
		requirePlaybookBytes(t, target.Dir, "local-only", "private")
		require.NoFileExists(t, filepath.Join(target.Dir, sourceFilesManifest))
	}
}

func TestPlaybookLegacyRejectsOtherOrigin(t *testing.T) {
	target, stage := legacyCheckout(t)
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: "other"}))
	p := sourcePublication{stage: stage, target: target.Dir, rename: os.Rename}
	require.ErrorContains(t, p.refresh(t.Context(), nil, target), "move it aside")
	require.NoError(t, os.Remove(provenancePath(target.Dir)))
	require.ErrorContains(t, p.refresh(t.Context(), nil, target), "move it aside")
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
}

func TestPlaybookCancelledPublication(t *testing.T) {
	stage, target := t.TempDir(), t.TempDir()
	refreshWrite(t, stage, "roles/task.yml", "test")
	keep := filepath.Join(target, "existing")
	require.NoError(t, os.Mkdir(keep, 0o700))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rename := func(from, to string) error { cancel(); return os.Rename(from, to) }
	require.ErrorIs(t, publishSource(ctx, stage, target, nil, rename), context.Canceled)
	require.DirExists(t, keep)
	require.NoDirExists(t, filepath.Join(target, "roles"))
	require.NoError(t, publishSource(t.Context(), stageWithRole(t), target, nil, os.Rename))
}

func stageWithRole(t *testing.T) string {
	t.Helper()
	stage := t.TempDir()
	refreshWrite(t, stage, "roles/task.yml", "test")
	return stage
}

func TestPlaybookReceiptInvalidDuringRefresh(t *testing.T) {
	target, stage := legacyCheckout(t)
	spec := &schema.VendorComponentSource{Uri: stage, Version: "old"}
	require.NoError(t, recordProvenance(target, "dev", spec))
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage, Version: "new"}))
	observed := false
	p := sourcePublication{stage: stage, target: target.Dir, rename: func(from, to string) error {
		if to == filepath.Join(target.Dir, sourceFilesManifest) {
			observed = true
			requirePlaybookBytes(t, target.Dir, "site.yml", "incoming")
			require.False(t, matchesCheckoutPin(target.Dir, spec))
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}}
	require.ErrorIs(t, p.refresh(t.Context(), nil, target), os.ErrPermission)
	require.True(t, observed)
	require.True(t, matchesCheckoutPin(target.Dir, spec))
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
}

func TestPlaybookRemovedFromPin(t *testing.T) {
	target, stage := legacyCheckout(t)
	require.NoError(t, os.Remove(filepath.Join(stage, "site.yml")))
	refreshWrite(t, stage, "other.yml", "current")
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage}))
	p := sourcePublication{stage: stage, target: target.Dir, rename: os.Rename}
	require.NoError(t, p.refresh(t.Context(), nil, target))
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
	files, err := InventoryFiles(target.Dir)
	require.NoError(t, err)
	require.NotContains(t, files, "site.yml")
	require.Contains(t, files, "other.yml")
}

func TestPlaybookWorkdirReceiptInvalidDuringRefresh(t *testing.T) {
	stage, target := t.TempDir(), t.TempDir()
	refreshWrite(t, stage, "site.yml", "new")
	refreshWrite(t, stage, workdirReceipt, `{"source_version":"new"}`)
	refreshWrite(t, target, "site.yml", "old")
	refreshWrite(t, target, workdirReceipt, `{"source_version":"old"}`)
	refreshWrite(t, target, sourceFilesManifest, `{"files":["site.yml"]}`)
	observed := false
	rename := func(from, to string) error {
		if to == filepath.Join(target, sourceFilesManifest) {
			observed = true
			require.NoFileExists(t, filepath.Join(target, workdirReceipt))
			requirePlaybookBytes(t, target, "site.yml", "new")
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	require.ErrorIs(t, publishSource(t.Context(), stage, target, nil, rename), os.ErrPermission)
	require.True(t, observed)
	requirePlaybookBytes(t, target, "site.yml", "old")
	requirePlaybookBytes(t, target, workdirReceipt, `{"source_version":"old"}`)
}

func TestPlaybookPublicationErrors(t *testing.T) {
	target := t.TempDir()
	refreshWrite(t, target, "file", "original")
	p := sourcePublication{target: filepath.Join(target, "file")}
	_, err := p.previousFiles(&Target{}, sourceFiles{})
	require.ErrorIs(t, err, errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, p.ensureDirectory(p.target), errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, p.ensureDirectory(filepath.Join(p.target, "child")), errUtils.ErrSourceCopyFailed)
	p.created = []string{target}
	require.ErrorIs(t, p.removeCreated(), errUtils.ErrSourceCopyFailed)
	requirePlaybookBytes(t, target, "file", "original")
}
