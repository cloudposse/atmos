package aws

import "github.com/cloudposse/atmos/pkg/auth/types"

// CredentialContract validates native plugin-to-AWS chains before authentication. A workload
// identity token is exchanged with AssumeRoleWithWebIdentity.
func (*assumeRoleIdentity) CredentialContract() types.CredentialContract {
	return types.CredentialContract{Accepts: []string{"aws/v1", types.WorkloadJWTContract}, Produces: []string{"aws/v1"}}
}
