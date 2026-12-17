package types

// CredentialFilesIdentity is an optional capability for identities that can keep
// their credential files in invocation-owned storage. The manager selects the scope;
// the identity owns the cloud-specific file format, layout, and access.
type CredentialFilesIdentity interface {
	// SetCredentialFilesBasePath overrides the credential file directory for this
	// identity. An empty path restores its configured or default storage.
	SetCredentialFilesBasePath(basePath string)
}

// FreshAuthenticationProvider requires the current credential source to be
// evaluated on every authentication. It extends AmbientProvider, which already
// excludes persistent caches, by also excluding process and passive cache reuse.
// Commands that launch children own temporary credential files for these providers.
type FreshAuthenticationProvider interface {
	AmbientProvider
	RequiresFreshAuthentication() bool
}

// ProviderRequiresFreshAuthentication reports the provider's opt-in freshness policy.
func ProviderRequiresFreshAuthentication(provider Provider) bool {
	policy, ok := provider.(FreshAuthenticationProvider)
	return ok && policy.IsAmbient() && policy.RequiresFreshAuthentication()
}

// FreshAuthenticationReporter exposes the resolved identity's policy without
// adding lifecycle methods to the general AuthManager interface.
type FreshAuthenticationReporter interface {
	RequiresFreshAuthentication(identityName string) bool
}

// ManagerRequiresFreshAuthentication queries the optional manager policy.
func ManagerRequiresFreshAuthentication(manager AuthManager, identityName string) bool {
	reporter, ok := manager.(FreshAuthenticationReporter)
	return ok && reporter.RequiresFreshAuthentication(identityName)
}
