package source

import (
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestPublicationPolicy(t *testing.T) {
	for kind, want := range map[string]publicationPolicy{
		cfg.AnsibleComponentType:        verifiedCheckout,
		cfg.TerraformComponentType:      terraformRuntime,
		cfg.HelmfileComponentType:       directCopy,
		cfg.CloudFormationComponentType: directCopy,
		"custom":                        directCopy,
	} {
		params := &ProvisionParams{ComponentType: kind}
		options, staged := publicationOptions(params, &Target{policy: policyFor(kind)}, &schema.VendorComponentSource{}, nil)
		var opts vendorSourceOptions
		for _, apply := range options {
			apply(&opts)
		}
		require.Equal(t, want, opts.policy, kind)
		require.Equal(t, want != directCopy, staged, kind)
		require.Equal(t, staged, opts.metadata != nil, kind)
	}
	// Even a staged publication with no selected runtime policy must not
	// interpret an authored state filename as live Terraform state.
	p := sourcePublication{target: t.TempDir()}
	refreshWrite(t, p.target, ".terraform.tfstate.lock.info", "authored")
	protected, err := p.runtimeProtection(nil, sourceFiles{})
	require.NoError(t, err)
	require.Nil(t, protected)
}
