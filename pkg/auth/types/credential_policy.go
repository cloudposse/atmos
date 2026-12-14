package types

// CredentialPolicyHandoff contains the input an identity can use to prove its
// credential target. Environment maps are read-only. A nil prepared environment
// denotes an identity handoff; a non-nil map denotes an environment handoff.
type CredentialPolicyHandoff struct {
	Credentials                  ICredentials
	PreparedEnvironment          map[string]string
	EnvironmentDefaults          map[string]string
	LateEnvironment              map[string]string
	ReappliesEnvironmentDefaults bool
	RootProviderKind             string
}

// VerifiedCredentialTarget is a non-secret, provider-defined target proven for
// a credential handoff. Source names the producer assigned by the host.
type VerifiedCredentialTarget struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
}
