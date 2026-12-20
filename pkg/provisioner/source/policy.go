package source

import cfg "github.com/cloudposse/atmos/pkg/config"

// Both explicit pulls and automatic provisioning select the same publication
// contract. Ordinary providers retain their existing copy behavior.
type publicationPolicy uint8

const (
	directCopy publicationPolicy = iota
	verifiedCheckout
	terraformRuntime
)

func policyFor(kind string) publicationPolicy {
	switch kind {
	case cfg.AnsibleComponentType:
		return verifiedCheckout
	case cfg.TerraformComponentType:
		return terraformRuntime
	default:
		return directCopy
	}
}
