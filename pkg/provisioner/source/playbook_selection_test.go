package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cockroacherrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPlaybookRollbackBlockedReceipt(t *testing.T) {
	for _, receipt := range []string{sharedReceipt, workdirReceipt} {
		ctx, cancel := context.WithCancel(t.Context())
		p := sourcePublication{target: t.TempDir(), stage: t.TempDir(), backup: t.TempDir()}
		for _, name := range []string{"site.yml", receipt} {
			refreshWrite(t, p.target, name, "old")
			refreshWrite(t, p.stage, name, "new")
		}
		p.rename = func(from, to string) error {
			if err := os.Rename(from, to); err != nil {
				return err
			}
			if to == filepath.Join(p.target, receipt) {
				// Make removal fail even on hosts where chmod cannot deny writes.
				require.NoError(t, os.Remove(to))
				refreshWrite(t, to, "blocked", "new")
				cancel()
			}
			return nil
		}
		err := p.publish(ctx, []string{"site.yml", receipt}, map[string]bool{"site.yml": true, receipt: true})
		cancel()
		require.ErrorContains(t, err, "rollback journal retained at "+p.backup)
		require.ErrorContains(t, err, "invalidate installed receipt")
		requirePlaybookBytes(t, p.target, "site.yml", "new")
		requirePlaybookBytes(t, p.backup, "site.yml", "old")
		requirePlaybookBytes(t, p.backup, receipt, "old")
	}
}

func TestPlaybookIsolatedInventory(t *testing.T) {
	target := &Target{Dir: t.TempDir(), IsWorkdir: true}
	refreshWrite(t, target.Dir, "site.yml", "local")
	refreshWrite(t, target.Dir, "nested/site.yml", "selected")
	require.Error(t, ValidateSourcePlaybook(target, target.Dir, "site.yml"))
	refreshWrite(t, target.Dir, sourceFilesManifest, `{"files":["nested/site.yml"]}`)
	require.ErrorContains(t, ValidateSourcePlaybook(target, target.Dir, "site.yml"), "absent")
	require.NoError(t, ValidateSourcePlaybook(target, filepath.Join(target.Dir, "nested"), "site.yml"))
	refreshWrite(t, target.Dir, sourceFilesManifest, `{"files":["site.yml","../unsafe"]}`)
	require.Error(t, ValidateSourcePlaybook(target, target.Dir, "site.yml"))
}

func TestPlaybookSharedFilterIdentity(t *testing.T) {
	target, src := legacyCheckout(t)
	spec := &schema.VendorComponentSource{Uri: src, IncludedPaths: []string{"*.yml"}, ExcludedPaths: []string{"other.yml"}}
	require.NoError(t, recordProvenance(target, "dev", spec))
	check := func(caller *schema.VendorComponentSource) error {
		return validateProvisionTarget(target, "prod", cfg.AnsibleComponentType, caller)
	}
	require.NoError(t, check(spec))
	other := *spec
	other.IncludedPaths = []string{"other.yml"}
	require.Error(t, check(&other))
	other = *spec
	other.ExcludedPaths = []string{"site.yml"}
	require.Error(t, check(&other))
	spec.IncludedPaths = nil
	spec.ExcludedPaths = nil
	require.NoError(t, recordProvenance(target, "dev", spec))
	data, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	refreshWrite(t, target.Dir, sharedReceipt, strings.Replace(string(data), "v2:", "", 1))
	require.Error(t, check(spec))
	requirePlaybookBytes(t, target.Dir, "site.yml", "edited\x00\r\n")
}

func TestPlaybookWorkdirSelection(t *testing.T) {
	stage := t.TempDir()
	refreshWrite(t, stage, "site.yml", "selected")
	spec := &schema.VendorComponentSource{Uri: "git::https://user:syntheticpass@example.org/repo.git?ref=v1&token=synthetictoken", TTL: "1h"}
	target := &Target{Dir: t.TempDir(), Instance: "demo", IsWorkdir: true}
	options, staged := publicationOptions(&ProvisionParams{Stack: "dev", ComponentType: cfg.AnsibleComponentType}, target, spec, &downloader.ResolvedArtifact{Declared: spec.Uri, Resolved: spec.Uri})
	require.True(t, staged)
	opts := &vendorSourceOptions{}
	for _, option := range options {
		option(opts)
	}
	require.NoError(t, opts.metadata(stage))
	data, err := os.ReadFile(filepath.Join(stage, workdirReceipt))
	require.NoError(t, err)
	require.NotContains(t, string(data), "synthetic")
	spec.Uri = "git::https://user:rotated@example.org/repo.git?ref=v1&token=rotated"
	needs, reason := needsProvisioning(stage, spec, true)
	require.False(t, needs, reason)
	spec.Uri = strings.Replace(spec.Uri, "ref=v1", "ref=v2", 1)
	needs, reason = needsProvisioning(stage, spec, true)
	require.True(t, needs)
	require.NotContains(t, reason, "rotated")
	spec.Uri = strings.Replace(spec.Uri, "ref=v2", "ref=v1", 1)
	spec.ExcludedPaths = []string{"site.yml"}
	needs, _ = needsProvisioning(stage, spec, true)
	require.True(t, needs)
}

func TestPlaybookFilteredCallers(t *testing.T) {
	src, base := t.TempDir(), t.TempDir()
	refreshWrite(t, src, "site.yml", "first")
	config := &schema.AtmosConfiguration{BasePath: base, AnsibleDirAbsolutePath: filepath.Join(base, "ansible")}
	provision := func(stack string, filters []any) error {
		section := map[string]any{"atmos_stack": stack, "atmos_component": "demo", "source": map[string]any{"uri": src, "excluded_paths": filters}}
		return AutoProvisionSource(t.Context(), config, cfg.AnsibleComponentType, section, nil, provisioner.OutputWriters{})
	}
	require.NoError(t, provision("dev", nil))
	require.NoError(t, provision("prod", []any{}))
	err := provision("prod", []any{"site.yml"})
	require.ErrorIs(t, err, errUtils.ErrSourceProvision)
	require.Contains(t, cockroacherrors.GetAllDetails(err), "Cannot verify the shared Ansible directory against the requested source, version and file filters")
	requirePlaybookBytes(t, filepath.Join(config.AnsibleDirAbsolutePath, "demo"), "site.yml", "first")
}

func TestPlaybookLegacyWorkdirRefresh(t *testing.T) {
	target := &Target{Dir: t.TempDir(), IsWorkdir: true}
	spec := &schema.VendorComponentSource{Uri: "git::https://example.org/demo.git?ref=v1", TTL: "1h"}
	refreshWrite(t, target.Dir, "site.yml", "previous")
	require.NoError(t, writeWorkdirMetadata(target.Dir, "demo", "dev", spec))
	needs, _ := needsTargetProvisioning(target, cfg.AnsibleComponentType, spec)
	require.True(t, needs)
	needs, _ = needsTargetProvisioning(target, cfg.TerraformComponentType, spec)
	require.False(t, needs)
}
