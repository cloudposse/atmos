package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"

	"github.com/cloudposse/atmos/pkg/schema"
)

func legacyCheckout(t *testing.T) (*Target, string) {
	t.Helper()
	target := &Target{policy: verifiedCheckout, Dir: filepath.Join(t.TempDir(), "demo"), Component: "demo"}
	src := t.TempDir()
	refreshWrite(t, src, "asset.yml", "incoming")
	refreshWrite(t, target.Dir, "asset.yml", "edited\x00\r\n")
	refreshWrite(t, target.Dir, "local-only", "private")
	require.NoError(t, WriteProvenance(target.Dir, &Provenance{Component: "demo", Source: src, Version: "old", ProvisionedAt: time.Now()}))
	return target, src
}

func requireCheckoutBytes(t *testing.T, dir, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	require.Equal(t, []byte(want), data)
}

func TestCheckoutLegacyFailure(t *testing.T) {
	for _, fail := range []string{"backup", "receipt"} {
		target, stage := legacyCheckout(t)
		require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage}))
		p := sourcePublication{stage: stage, target: target.Dir, rename: func(from, to string) error {
			if fail == "backup" && from == filepath.Join(target.Dir, "asset.yml") {
				return os.ErrPermission
			}
			if fail == "receipt" && to == filepath.Join(target.Dir, sourceFilesManifest) {
				return os.ErrPermission
			}
			return os.Rename(from, to)
		}}
		require.ErrorIs(t, p.refresh(t.Context(), nil, target), os.ErrPermission)
		requireCheckoutBytes(t, target.Dir, "asset.yml", "edited\x00\r\n")
		requireCheckoutBytes(t, target.Dir, "local-only", "private")
		require.NoFileExists(t, filepath.Join(target.Dir, sourceFilesManifest))
	}
}

func TestCheckoutLegacyRejectsOtherOrigin(t *testing.T) {
	target, stage := legacyCheckout(t)
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: "other"}))
	p := sourcePublication{stage: stage, target: target.Dir, rename: os.Rename}
	require.ErrorContains(t, p.refresh(t.Context(), nil, target), "move it aside")
	require.NoError(t, os.Remove(provenancePath(target.Dir)))
	require.ErrorContains(t, p.refresh(t.Context(), nil, target), "move it aside")
	requireCheckoutBytes(t, target.Dir, "asset.yml", "edited\x00\r\n")
}

func TestCheckoutCancelledPublication(t *testing.T) {
	stage, target := t.TempDir(), t.TempDir()
	refreshWrite(t, stage, "nested/data.yml", "test")
	keep := filepath.Join(target, "existing")
	require.NoError(t, os.Mkdir(keep, 0o700))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rename := func(from, to string) error { cancel(); return os.Rename(from, to) }
	require.ErrorIs(t, publishSource(ctx, stage, target, nil, rename), context.Canceled)
	require.DirExists(t, keep)
	require.NoDirExists(t, filepath.Join(target, "nested"))
	require.NoError(t, publishSource(t.Context(), stageWithNestedFile(t), target, nil, os.Rename))
}

func stageWithNestedFile(t *testing.T) string {
	t.Helper()
	stage := t.TempDir()
	refreshWrite(t, stage, "nested/data.yml", "test")
	return stage
}

func TestCheckoutReceiptInvalidDuringRefresh(t *testing.T) {
	target, stage := legacyCheckout(t)
	spec := &schema.VendorComponentSource{Uri: stage, Version: "old"}
	require.NoError(t, recordProvenance(target, "dev", spec))
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage, Version: "new"}))
	observed := false
	p := sourcePublication{stage: stage, target: target.Dir, rename: func(from, to string) error {
		if to == filepath.Join(target.Dir, sourceFilesManifest) {
			observed = true
			requireCheckoutBytes(t, target.Dir, "asset.yml", "incoming")
			require.False(t, matchesCheckoutPin(target.Dir, spec))
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}}
	require.ErrorIs(t, p.refresh(t.Context(), nil, target), os.ErrPermission)
	require.True(t, observed)
	require.True(t, matchesCheckoutPin(target.Dir, spec))
	requireCheckoutBytes(t, target.Dir, "asset.yml", "edited\x00\r\n")
}

func TestCheckoutRemovedFromPin(t *testing.T) {
	target, stage := legacyCheckout(t)
	require.NoError(t, os.Remove(filepath.Join(stage, "asset.yml")))
	refreshWrite(t, stage, "second.yml", "current")
	require.NoError(t, recordProvenance(&Target{Dir: stage, Component: "demo"}, "dev", &schema.VendorComponentSource{Uri: stage}))
	p := sourcePublication{stage: stage, target: target.Dir, rename: os.Rename}
	require.NoError(t, p.refresh(t.Context(), nil, target))
	requireCheckoutBytes(t, target.Dir, "asset.yml", "edited\x00\r\n")
	files, err := InventoryFiles(target.Dir)
	require.NoError(t, err)
	require.NotContains(t, files, "asset.yml")
	require.Contains(t, files, "second.yml")
}

func TestCheckoutWorkdirReceiptInvalidDuringRefresh(t *testing.T) {
	stage, target := t.TempDir(), t.TempDir()
	refreshWrite(t, stage, "asset.yml", "new")
	refreshWrite(t, stage, workdirReceipt, `{"source_version":"new"}`)
	refreshWrite(t, target, "asset.yml", "old")
	refreshWrite(t, target, workdirReceipt, `{"source_version":"old"}`)
	refreshWrite(t, target, sourceFilesManifest, `{"files":["asset.yml"]}`)
	observed := false
	rename := func(from, to string) error {
		if to == filepath.Join(target, sourceFilesManifest) {
			observed = true
			require.NoFileExists(t, filepath.Join(target, workdirReceipt))
			requireCheckoutBytes(t, target, "asset.yml", "new")
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	require.ErrorIs(t, (&sourcePublication{stage: stage, target: target, rename: rename, policy: verifiedCheckout}).refresh(t.Context(), nil, nil), os.ErrPermission)
	require.True(t, observed)
	requireCheckoutBytes(t, target, "asset.yml", "old")
	requireCheckoutBytes(t, target, workdirReceipt, `{"source_version":"old"}`)
}

func TestCheckoutPublicationErrors(t *testing.T) {
	target := t.TempDir()
	refreshWrite(t, target, "file", "original")
	p := sourcePublication{target: filepath.Join(target, "file")}
	_, err := p.previousFiles(&Target{}, sourceFiles{})
	require.ErrorIs(t, err, errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, p.ensureDirectory(p.target), errUtils.ErrSourceCopyFailed)
	require.ErrorIs(t, p.ensureDirectory(filepath.Join(p.target, "child")), errUtils.ErrSourceCopyFailed)
	p.created = []string{target}
	require.ErrorIs(t, p.removeCreated(), errUtils.ErrSourceCopyFailed)
	requireCheckoutBytes(t, target, "file", "original")
}
