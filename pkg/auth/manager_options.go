package auth

import "github.com/cloudposse/atmos/pkg/auth/types"

// AuthExecCredentialFilesBasePathEnv is an internal marker passed to child processes so
// nested Atmos helpers share their auth exec invocation's credential file storage.
const AuthExecCredentialFilesBasePathEnv = "_ATMOS_AUTH_EXEC_CREDENTIAL_FILES_BASE_PATH"

// ManagerOption configures an authentication manager for a single invocation.
type ManagerOption func(*manager)

// WithCredentialFilesBasePath scopes credential files of capable identities with ambient
// providers to an invocation-owned directory. Each identity owns its file format and layout.
// The caller owns cleanup. Explicit options override the scope inherited from the environment.
func WithCredentialFilesBasePath(basePath string) ManagerOption {
	return func(m *manager) {
		m.credentialFilesBasePath = basePath
	}
}

// usesScopedCredentialFiles reports whether an identity supports invocation-owned files
// and its root provider resolves credentials from the environment.
func (m *manager) usesScopedCredentialFiles(identityName string) bool {
	if m.credentialFilesBasePath == "" {
		return false
	}
	if _, ok := m.identities[identityName].(types.CredentialFilesIdentity); !ok {
		return false
	}
	provider := m.providers[m.resolveProviderForIdentity(identityName)]
	return types.ProviderIsAmbient(provider)
}

// applyManagerOptions configures a newly constructed manager and propagates its final file scope to
// identities that support invocation-owned storage.
func applyManagerOptions(authManager types.AuthManager, options ...ManagerOption) types.AuthManager {
	// These options are only applied to managers constructed by NewAuthManager.
	m := authManager.(*manager)
	for _, option := range options {
		option(m)
	}
	m.configureScopedCredentialFiles()
	return m
}

// configureScopedCredentialFiles delegates invocation-owned storage to capable identities
// with ambient providers, preserving shared storage otherwise.
func (m *manager) configureScopedCredentialFiles() {
	for name, identity := range m.identities {
		if receiver, ok := identity.(types.CredentialFilesIdentity); ok {
			basePath := ""
			if m.usesScopedCredentialFiles(name) {
				basePath = m.credentialFilesBasePath
			}
			receiver.SetCredentialFilesBasePath(basePath)
		}
	}
}
