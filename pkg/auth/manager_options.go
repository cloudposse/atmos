package auth

import (
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
)

// AuthExecCredentialFilesBasePathEnv is an internal marker passed to child processes so
// nested Atmos helpers share their auth exec invocation's credential file storage.
const AuthExecCredentialFilesBasePathEnv = "_ATMOS_AUTH_EXEC_CREDENTIAL_FILES_BASE_PATH"

// ManagerOption configures an authentication manager for a single invocation.
type ManagerOption func(*manager)

// WithCredentialFilesBasePath scopes credential files of capable identities requiring
// fresh authentication to an invocation-owned directory. Each identity owns its file format and layout.
// The caller owns cleanup. Explicit options override the scope inherited from the environment.
func WithCredentialFilesBasePath(basePath string) ManagerOption {
	return func(m *manager) {
		m.credentialFilesBasePath = basePath
	}
}

// WithCredentialFilesAllocator lets an invocation own private files only when
// a fresh identity needs them. An inherited scope takes precedence.
func WithCredentialFilesAllocator(allocate func() (string, error)) ManagerOption {
	return func(m *manager) { m.allocateCredentialFiles = allocate }
}

func (m *manager) ensureCredentialFilesScope(identity string) error {
	if m.allocateCredentialFiles == nil || m.credentialFilesBasePath != "" || !m.RequiresFreshAuthentication(identity) {
		return nil
	}
	dir, err := m.allocateCredentialFiles()
	if err != nil {
		return err
	}
	m.credentialFilesBasePath = dir
	m.configureScopedCredentialFiles()
	return nil
}

// usesScopedCredentialFiles reports whether an identity supports invocation-owned files
// and its root provider requires fresh authentication.
func (m *manager) usesScopedCredentialFiles(identityName string) bool {
	if m.credentialFilesBasePath == "" {
		return false
	}
	if _, ok := m.identities[identityName].(types.CredentialFilesIdentity); !ok {
		return false
	}
	return m.RequiresFreshAuthentication(identityName)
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
// requiring fresh authentication, preserving shared storage otherwise.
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

// RequiresFreshAuthentication reports the resolved identity's root-provider policy.
func (m *manager) RequiresFreshAuthentication(identityName string) bool {
	defer perf.Track(nil, "auth.Manager.RequiresFreshAuthentication")()
	provider := m.providers[m.resolveProviderForIdentity(m.canonicalIdentityName(identityName))]
	return types.ProviderRequiresFreshAuthentication(provider)
}

// requireCurrentAuthentication keeps passive environment export from exposing
// credential files left by another invocation. It does not initiate authentication.
func (m *manager) requireCurrentAuthentication(identityName string) error {
	if !m.RequiresFreshAuthentication(identityName) || m.authenticatedIdentities[identityName] {
		return nil
	}
	return errUtils.Build(errUtils.ErrNoCredentialsFound).
		WithHint("Authenticate this identity in the current invocation. For environment export, use 'atmos auth env --login'.").Err()
}
