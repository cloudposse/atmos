package source

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCheckoutQueryFingerprint(t *testing.T) {
	require.NotEqual(t, SourceFingerprint("https://host/data?file=v1"), SourceFingerprint("https://host/data?file=v2"))
	require.Empty(t, SourceFingerprint("https://host/data?unknown_selector=secret"))
	require.Equal(t, SourceFingerprint("https://host/data?file=v1"), SourceFingerprint("https://host/data?X-Amz-Signature=secret&file=v1"))
	target := &Target{policy: verifiedCheckout, Dir: t.TempDir(), Component: "demo"}
	refreshWrite(t, target.Dir, "asset.yml", "old")
	spec := &schema.VendorComponentSource{Uri: "git::https://user:password@example.org/repo.git?ref=v1&token=secret"}
	require.NoError(t, recordProvenance(target, "dev", spec))
	data, err := os.ReadFile(provenancePath(target.Dir))
	require.NoError(t, err)
	require.NotContains(t, string(data), "password")
	require.NotContains(t, string(data), "secret")
	spec.Uri = "git::https://example.org/repo.git?token=rotated&ref=v1"
	require.NoError(t, validateProvisionTarget(target, "prod", spec))
	spec.Uri = "git::https://example.org/repo.git?ref=v2&token=secret"
	require.ErrorIs(t, validateProvisionTarget(target, "prod", spec), errUtils.ErrSourceProvision)
	spec.Uri = "git::https://example.org/repo.git"
	require.ErrorIs(t, validateProvisionTarget(target, "prod", spec), errUtils.ErrSourceProvision)
	require.NoError(t, WriteProvenance(target.Dir, &Provenance{Component: "demo", Source: spec.Uri, ProvisionedAt: time.Now()}))
	require.ErrorIs(t, validateProvisionTarget(target, "prod", spec), errUtils.ErrSourceProvision)
}
