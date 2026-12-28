package auth

import (
	"context"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

// postAuthenticateIdentity runs the target identity's post-authentication setup with the given
// credentials: it publishes the session (for example AWS profile files), populates the auth
// context and stack environment, and stores any delivery state the identity hands to child
// processes. A passive cache check uses adoptCachedSession instead, which publishes nothing.
func (m *manager) postAuthenticateIdentity(ctx context.Context, identityName string, creds types.ICredentials) error {
	identity, exists := m.identities[identityName]
	if !exists {
		return nil
	}
	// Get the root provider name from the authentication chain.
	// The chain is [provider, identity1, identity2, ..., targetIdentity].
	// We use the first element (root provider) for file storage to ensure
	// consistent directory structure regardless of identity chaining.
	rootProviderName := m.chain[0]

	// Get or create auth context in stackInfo.
	var authContext *schema.AuthContext
	if m.stackInfo != nil {
		if m.stackInfo.AuthContext == nil {
			m.stackInfo.AuthContext = &schema.AuthContext{}
		}
		authContext = m.stackInfo.AuthContext
	}

	if err := identity.PostAuthenticate(ctx, &types.PostAuthenticateParams{
		AuthContext:  authContext,
		StackInfo:    m.stackInfo,
		ProviderName: rootProviderName,
		IdentityName: identityName,
		Credentials:  creds,
		Manager:      m,
		Realm:        m.identityCredentialRealm(identityName),
	}); err != nil {
		// Keep structured details and hints from the identity error. Emulator
		// identities use those hints to tell the user how to start the selected
		// emulator when it is not running.
		return errUtils.Build(errUtils.ErrAuthenticationFailed).
			WithCause(err).
			WithExplanation("Post-authentication failed.").
			Err()
	}
	return nil
}

// sessionAdopter is implemented by identities that keep delivery state in memory, such as an
// env-delivered AWS identity. It is optional: identities without in-memory delivery state need
// no adoption to hand a process-cached session to child processes.
type sessionAdopter interface {
	AdoptSession(params *types.PostAuthenticateParams) error
}

// adoptCachedSession hands an approved, process-cached session to this manager's identity without
// publishing it again, so a passive check never depends on rewriting storage that is already valid.
// The stack info is passed read-only so the identity resolves the same component settings, such as
// a component-selected region, as post-authentication does; no auth context is supplied or written.
func (m *manager) adoptCachedSession(identityName string, creds types.ICredentials) error {
	adopter, ok := m.identities[identityName].(sessionAdopter)
	if !ok {
		return nil
	}
	return adopter.AdoptSession(&types.PostAuthenticateParams{
		StackInfo:    m.stackInfo,
		ProviderName: m.chain[0],
		IdentityName: identityName,
		Credentials:  creds,
		Manager:      m,
		Realm:        m.identityCredentialRealm(identityName),
	})
}

// processCachedWhoami passively serves a session this process already authenticated for the
// identity's chain. found is false when the process cache holds no usable session. On a hit the
// identity is bound to this manager and its chain, as storage lookups do, so its whoami
// environment resolves, and it adopts the session for delivery.
func (m *manager) processCachedWhoami(ctx context.Context, identityName string) (*types.WhoamiInfo, bool, error) {
	creds := m.processCachedIdentityCredentials(identityName)
	if creds == nil {
		return nil, false, nil
	}
	if err := m.checkCredentialHandoff(ctx, identityName, guard.CredentialIdentityDelivery, creds, nil); err != nil {
		return nil, true, err
	}
	if err := m.setIdentityManager(identityName); err != nil {
		return nil, true, err
	}
	if err := m.adoptCachedSession(identityName, creds); err != nil {
		return nil, true, err
	}
	return m.buildWhoamiInfo(identityName, creds), true, nil
}
