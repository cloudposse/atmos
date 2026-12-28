package auth

import (
	"context"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// postAuthenticateIdentity runs the target identity's post-authentication setup with the given
// credentials. Besides the auth context and stack environment, this restores the identity's
// delivery state, such as the session an env-delivered AWS identity hands to child processes.
// It makes no provider or STS calls, so it can also materialize a session served from the
// process credential cache on a manager whose identity instance did not authenticate it.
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
