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
type DesktopResolver func(ctx context.Context, account, reference string) (string, error)

var desktopResolver atomic.Pointer[DesktopResolver]

// RegisterDesktopResolver binds the desktop plugin for one CLI invocation.
func RegisterDesktopResolver(resolve DesktopResolver) func() {
	desktopResolver.Store(&resolve)
	return func() { desktopResolver.CompareAndSwap(&resolve, nil) }
}

type desktopClient struct {
	account string
	resolve DesktopResolver
}

func desktopClientFor(account string) (onePasswordClient, error) {
	resolve := desktopResolver.Load()
	if resolve == nil {
		return nil, fmt.Errorf("%w: for desktop sign-in install cloudposse/auth-onepassword under plugins.packages.onepassword-desktop", store.ErrOnePasswordNoAuth)
	}
	return &desktopClient{account: account, resolve: *resolve}, nil
}

func (c *desktopClient) Resolve(ctx context.Context, reference string) (string, error) {
	return c.resolve(ctx, c.account, reference)
}

var errDesktopReadOnly = errors.New("1Password desktop access is read-only: use Connect or a Service Account for writes")

func (*desktopClient) Set(context.Context, string, string) error { return errDesktopReadOnly }
func (*desktopClient) Delete(context.Context, string) error      { return errDesktopReadOnly }

var errDesktopStatusUnsupported = errors.New("1Password desktop cannot verify existence without retrieving secret values: use Connect or a Service Account")

func (*desktopClient) Exists(context.Context, string) (bool, error) {
	return false, errDesktopStatusUnsupported
}
