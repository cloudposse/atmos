package types

// CredentialFilesIdentity is an optional capability for identities that can keep
// their credential files in invocation-owned storage. The manager selects the scope;
// the identity owns the cloud-specific file format, layout, and access.
type CredentialFilesIdentity interface {
	// SetCredentialFilesBasePath overrides the credential file directory for this
	// identity. An empty path restores its configured or default storage.
	SetCredentialFilesBasePath(basePath string)
}
