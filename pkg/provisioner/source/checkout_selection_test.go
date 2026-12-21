package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/downloader"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCheckoutRollbackBlockedReceipt(t *testing.T) {
	for _, receipt := range []string{sharedReceipt, workdirReceipt} {
		ctx, cancel := context.WithCancel(t.Context())
		p := sourcePublication{target: t.TempDir(), stage: t.TempDir(), backup: t.TempDir()}
		for _, name := range []string{"asset.yml", receipt} {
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
		err := p.publish(ctx, []string{"asset.yml", receipt}, map[string]bool{"asset.yml": true, receipt: true})
		cancel()
		require.ErrorContains(t, err, "rollback journal retained at "+p.backup)
		require.ErrorContains(t, err, "invalidate installed receipt")
		requireCheckoutBytes(t, p.target, "asset.yml", "new")
		requireCheckoutBytes(t, p.backup, "asset.yml", "old")
		requireCheckoutBytes(t, p.backup, receipt, "old")
	}
}

func TestCheckoutSharedFilterIdentity(t *testing.T) {
	target, src := legacyCheckout(t)
	spec := &schema.VendorComponentSource{Uri: src, IncludedPaths: []string{"*.yml"}, ExcludedPaths: []string{"second.yml"}}
	require.NoError(t, recordProvenance(target, "dev", spec))
	check := func(caller *schema.VendorComponentSource) error {
		return validateProvisionTarget(target, "prod", caller)
	}
	require.NoError(t, check(spec))
	other := *spec
	other.IncludedPaths = []string{"second.yml"}
	require.Error(t, check(&other))
	other = *spec
	other.ExcludedPaths = []string{"asset.yml"}
	require.Error(t, check(&other))
	spec.IncludedPaths = nil
	spec.ExcludedPaths = nil
	require.NoError(t, recordProvenance(target, "dev", spec))
	data, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	refreshWrite(t, target.Dir, sharedReceipt, strings.Replace(string(data), "v2:", "", 1))
	require.Error(t, check(spec))
	requireCheckoutBytes(t, target.Dir, "asset.yml", "edited\x00\r\n")
}

func TestCheckoutWorkdirSelection(t *testing.T) {
	stage := t.TempDir()
	refreshWrite(t, stage, "asset.yml", "selected")
	spec := &schema.VendorComponentSource{Uri: "git::https://user:syntheticpass@example.org/repo.git?ref=v1&token=synthetictoken", TTL: "1h"}
	target := &Target{policy: verifiedCheckout, Dir: t.TempDir(), Instance: "demo", IsWorkdir: true}
	options, staged := publicationOptions(&ProvisionParams{Stack: "dev"}, target, spec, &downloader.ResolvedArtifact{Declared: spec.Uri, Resolved: spec.Uri})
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
	spec.ExcludedPaths = []string{"asset.yml"}
	needs, _ = needsProvisioning(stage, spec, true)
	require.True(t, needs)
}

func TestCheckoutLegacyWorkdirRefresh(t *testing.T) {
	target := &Target{policy: verifiedCheckout, Dir: t.TempDir(), IsWorkdir: true}
	spec := &schema.VendorComponentSource{Uri: "git::https://example.org/demo.git?ref=v1", TTL: "1h"}
	refreshWrite(t, target.Dir, "asset.yml", "previous")
	require.NoError(t, writeWorkdirMetadata(target.Dir, "demo", "dev", spec))
	needs, _ := needsTargetProvisioning(target, spec)
	require.True(t, needs)
	target.policy = terraformRuntime
	needs, _ = needsTargetProvisioning(target, spec)
	require.False(t, needs)
}
