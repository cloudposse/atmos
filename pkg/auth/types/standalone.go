package types

//go:generate go run go.uber.org/mock/mockgen -source=$GOFILE -destination=mock_standalone.go -package=$GOPACKAGE

import "context"

// Standalone identity kinds: root identities that authenticate without an upstream
// provider step (no `via`). Centralizing this vocabulary here (the shared types layer)
// keeps the generic auth chain manager free of imports on concrete identity
// implementations — the manager asks `types`, never `identities/aws|ambient|emulator`.
const (
	IdentityKindAWSUser    = "aws/user"
	IdentityKindAWSAmbient = "aws/ambient"
	IdentityKindAmbient    = "ambient"
	IdentityKindOCIUser    = "oci/user"

	// IdentityKindHCPServicePrincipal is a HashiCorp Cloud Platform service principal (client credentials).
	IdentityKindHCPServicePrincipal = "hcp/service-principal"

	// ProviderNameAWSUser is the synthetic provider name an aws/user identity reports.
	// Such identities own their credential files directly rather than through a
	// configured provider, so the chain root maps to this name instead of the identity's.
	ProviderNameAWSUser = "aws-user"

	// ProviderNameAWSCredentialProcess is the synthetic provider name an aws/credential-process
	// identity reports. Its Atmos-managed credential files live under this name.
	ProviderNameAWSCredentialProcess = "aws-credential-process"
)

// IsStandaloneIdentityKind reports whether an identity of the given kind authenticates
// without an upstream provider step (no `via`). Standalone identities can be targets
// or roots of longer chains and are dispatched directly by the manager. Covers aws/user,
// aws/ambient, aws/credential-process, generic ambient, and every emulator-bound kind.
//
// This is the config-level (kind string) detection used while building chains, where
// constructed identity instances are not always available. The instance-level
// counterpart is the StandaloneIdentity interface below.
func IsStandaloneIdentityKind(kind string) bool {
	switch kind {
	case IdentityKindAWSUser, IdentityKindAWSAmbient, IdentityKindAWSCredentialProcess, IdentityKindAmbient, IdentityKindOCIUser, IdentityKindHCPServicePrincipal:
		return true
	default:
		return IsEmulatorIdentityKind(kind)
	}
}

// StandaloneProviderName returns the synthetic provider name a standalone identity
// reports when it differs from the identity's own name. An aws/user identity owns a
// dedicated "aws-user" provider and an aws/credential-process identity owns
// "aws-credential-process"; other standalone identities report their own name, so
// this returns ok=false for them (callers fall back to the identity name).
func StandaloneProviderName(kind string) (string, bool) {
	switch kind {
	case IdentityKindAWSUser:
		return ProviderNameAWSUser, true
	case IdentityKindAWSCredentialProcess:
		return ProviderNameAWSCredentialProcess, true
	default:
		return "", false
	}
}

// StandaloneIdentity is the optional interface implemented by identities that
// authenticate without an upstream provider step. The auth chain manager dispatches to
// these directly through this interface instead of special-casing concrete identity
// kinds, so adding a new standalone identity needs no edit to the generic manager.
// Implemented by aws/user, aws/ambient, aws/credential-process, generic ambient, and the
// emulator-bound identities.
type StandaloneIdentity interface {
	// IsStandalone reports whether this identity authenticates without a provider step.
	IsStandalone() bool

	// AuthenticateStandalone authenticates this identity directly, with no upstream
	// credentials. The returned credentials may be nil for identities that mint nothing
	// (ambient, emulator).
	AuthenticateStandalone(ctx context.Context) (ICredentials, error)
}
