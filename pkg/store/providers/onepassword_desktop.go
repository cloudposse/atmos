package providers

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/cloudposse/atmos/pkg/store"
)

// DesktopResolver is the command's shared native plugin session, independent of
// how many times stack processing rebuilds the store registry.
type DesktopResolver func(ctx context.Context, scope, account, reference string) (string, error)

var desktopResolver atomic.Pointer[DesktopResolver]

// RegisterDesktopResolver binds the desktop plugin for one CLI invocation.
func RegisterDesktopResolver(resolve DesktopResolver) func() {
	desktopResolver.Store(&resolve)
	return func() { desktopResolver.CompareAndSwap(&resolve, nil) }
}

type desktopClient struct {
	scope, identity string
	resolver        store.AuthContextResolver
	account         string
	resolve         DesktopResolver
}

func desktopClientFor(account string) (onePasswordClient, error) {
	resolve := desktopResolver.Load()
	if resolve == nil {
		return nil, fmt.Errorf("%w: for desktop sign-in install cloudposse/auth-onepassword under plugins.packages.onepassword-desktop", store.ErrOnePasswordNoAuth)
	}
	return &desktopClient{account: account, resolve: *resolve}, nil
}

func (c *desktopClient) Resolve(ctx context.Context, reference string) (string, error) {
	account := c.account
	if c.identity != "" {
		resolver, ok := c.resolver.(store.OnePasswordAuthContextResolver)
		if !ok {
			return "", fmt.Errorf("%w: 1Password identity %q requires an auth resolver", store.ErrIdentityNotConfigured, c.identity)
		}
		var err error
		account, err = resolver.ResolveOnePasswordAccount(ctx, c.identity)
		if err != nil {
			return "", fmt.Errorf("%w: 1Password identity %q: %w", store.ErrAuthContextNotAvailable, c.identity, err)
		}
		if account == "" {
			return "", store.ErrAuthContextNotAvailable
		}
	}
	return c.resolve(ctx, c.scope, account, reference)
}

var errDesktopReadOnly = errors.New("1Password desktop access is read-only: use Connect or a Service Account for writes")

func (*desktopClient) Set(context.Context, string, string) error { return errDesktopReadOnly }
func (*desktopClient) Delete(context.Context, string) error      { return errDesktopReadOnly }

var errDesktopStatusUnsupported = fmt.Errorf("%w: 1Password desktop cannot verify existence without retrieving secret values. Use Connect or a Service Account", store.ErrStatusUnsupported)

func (*desktopClient) Exists(context.Context, string) (bool, error) {
	return false, errDesktopStatusUnsupported
}

var _ store.BoundIdentityStore = (*OnePasswordStore)(nil)

func (s *OnePasswordStore) SetAuthContext(resolver store.AuthContextResolver, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity, reset := store.Rebind(s.identity, s.resolver, name, resolver)
	if reset {
		s.client = nil
		s.initErr = nil
	}
	s.identity = identity
	s.resolver = resolver
}

func (s *OnePasswordStore) ResetAuthContext() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.client = nil
	s.initErr = nil
	s.resolver = nil
	s.identity = ""
}

func (s *OnePasswordStore) IdentityName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.identity
}

func (s *OnePasswordStore) AuthResolver() store.AuthContextResolver {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolver
}

func (*OnePasswordStore) UsesExplicitIdentity() bool { return true }
