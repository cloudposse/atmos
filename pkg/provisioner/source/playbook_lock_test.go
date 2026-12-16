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
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPlaybookQueryFingerprint(t *testing.T) {
	require.NotEqual(t, SourceFingerprint("https://host/data?file=v1"), SourceFingerprint("https://host/data?file=v2"))
	require.Empty(t, SourceFingerprint("https://host/data?unknown_selector=secret"))
	require.Equal(t, SourceFingerprint("https://host/data?file=v1"), SourceFingerprint("https://host/data?X-Amz-Signature=secret&file=v1"))
	target := &Target{Dir: t.TempDir(), Component: "demo"}
	refreshWrite(t, target.Dir, "site.yml", "old")
	spec := &schema.VendorComponentSource{Uri: "git::https://user:password@example.org/repo.git?ref=v1&token=secret"}
	require.NoError(t, recordProvenance(target, "dev", spec))
	data, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	require.NotContains(t, string(data), "password")
	require.NotContains(t, string(data), "secret")
	spec.Uri = "git::https://example.org/repo.git?token=rotated&ref=v1"
	require.NoError(t, validateProvisionTarget(target, "prod", cfg.AnsibleComponentType, spec))
	spec.Uri = "git::https://example.org/repo.git?ref=v2&token=secret"
	require.ErrorIs(t, validateProvisionTarget(target, "prod", cfg.AnsibleComponentType, spec), errUtils.ErrSourceProvision)
	spec.Uri = "git::https://example.org/repo.git"
	require.ErrorIs(t, validateProvisionTarget(target, "prod", cfg.AnsibleComponentType, spec), errUtils.ErrSourceProvision)
	require.NoError(t, WriteProvenance(target.Dir, &Provenance{Component: "demo", Source: spec.Uri, ProvisionedAt: time.Now()}))
	require.ErrorIs(t, validateProvisionTarget(target, "prod", cfg.AnsibleComponentType, spec), errUtils.ErrSourceProvision)
}

func TestPlaybookMarkerFailureLeavesNoCheckout(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "site.yml", "first")
	refreshWrite(t, src, ".atmos", "invalid")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	section := map[string]any{"atmos_stack": "dev", "atmos_component": "demo", "source": src}
	target := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	provision := func() error {
		return AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	require.Error(t, provision())
	require.NoDirExists(t, target)
	require.NoError(t, os.Remove(filepath.Join(src, ".atmos")))
	require.NoError(t, provision())
	require.FileExists(t, provenancePath(target))
	require.FileExists(t, filepath.Join(target, "site.yml"))
}

func TestPlaybookTargetWaitsForExecution(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "site.yml", "first")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	target := filepath.Join(config.AnsibleDirAbsolutePath, "demo")
	provision := func(ctx context.Context) error {
		section := map[string]any{"atmos_stack": "dev", "atmos_component": "demo", "source": src}
		return AutoProvisionSource(ctx, config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	err := WithPlaybookSourceLock(t.Context(), target, func(locked context.Context) error {
		refreshWrite(t, target, "site.yml", "in progress")
		wait, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, provision(wait), context.DeadlineExceeded)
		require.NoError(t, os.Remove(filepath.Join(target, "site.yml")))
		require.NoError(t, provision(locked))
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, provision(t.Context()))
	data, err := os.ReadFile(filepath.Join(target, "site.yml"))
	require.NoError(t, err)
	require.Equal(t, "first", string(data))
}

func TestSharedSelectorRejectedBeforePublication(t *testing.T) {
	target, src := legacyCheckout(t)
	parent := filepath.Dir(target.Dir)
	config := &schema.AtmosConfiguration{BasePath: parent, AnsibleDirAbsolutePath: parent}
	before, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	for _, component := range []string{"demo", "fresh"} {
		section := map[string]any{"atmos_component": component, "atmos_stack": "dev", "source": src + "?custom=never-print-this"}
		params := &ProvisionParams{AtmosConfig: config, ComponentType: cfg.AnsibleComponentType, Component: component, Stack: "dev", Force: true, ComponentConfig: section}
		for _, failure := range []error{
			Provision(t.Context(), params),
			AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{}),
		} {
			require.ErrorIs(t, failure, errUtils.ErrSourceInvalidSpec)
			require.NotContains(t, failure.Error(), "never-print-this")
		}
	}
	require.NoDirExists(t, filepath.Join(parent, "fresh"))
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
	after, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.NoFileExists(t, filepath.Join(target.Dir, sourceFilesManifest))
}
