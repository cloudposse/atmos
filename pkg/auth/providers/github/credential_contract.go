package github

import "github.com/cloudposse/atmos/pkg/auth/types"

// CredentialContract declares that the provider produces a workload identity token, so a chain
// to an identity that cannot consume one fails before authentication.
func (*oidcProvider) CredentialContract() types.CredentialContract {
	return types.CredentialContract{Produces: []string{types.WorkloadJWTContract}}
}
