// Package onepassword bridges Atmos Auth to the command's native desktop session.
// Only an account selector crosses the identity boundary. The SDK stays in the plugin.
package onepassword

import (
	"context"
	"fmt"
	"maps"
	"sync/atomic"
	"time"

	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/registry"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	accountKey   = "account"
	ProviderKind = "onepassword/desktop"
	IdentityKind = "onepassword/account"
)

// Session is installed by plugin bootstrap for the duration of a command.
type Session struct {
	Login       func(context.Context, string, string) (string, error)
	Forget      func(context.Context, string) error
	DisplayName func(string) string
}

// Register installs the lazy desktop adapters for one command. No native
// code is loaded until the store or an explicit login needs desktop access.
func (s *Session) Register() (func(), error) {
	defer perf.Track(nil, "onepassword.Session.Register")()

	return registry.RegisterBatch(registry.Registration{
		Providers:  map[string]registry.ProviderConfigConstructor{ProviderKind: s.newProvider},
		Identities: map[string]registry.IdentityConfigConstructor{IdentityKind: s.newIdentity},
	})
}

type binding struct {
	name, kind string
	session    *Session
}

func (b *binding) Kind() string {
	defer perf.Track(nil, "onepassword.binding.Kind")()
	return b.kind
}

func (b *binding) Name() string {
	defer perf.Track(nil, "onepassword.binding.Name")()
	return b.name
}

func (*binding) SetRealm(string) {
	defer perf.Track(nil, "onepassword.binding.SetRealm")()
}

func (*binding) Validate() error {
	defer perf.Track(nil, "onepassword.binding.Validate")()
	return nil
}

func (*binding) Environment() (map[string]string, error) {
	defer perf.Track(nil, "onepassword.binding.Environment")()
	return nil, nil
}

func (*binding) Paths() ([]types.Path, error) {
	defer perf.Track(nil, "onepassword.binding.Paths")()
	return nil, nil
}

func (*binding) PrepareEnvironment(_ context.Context, env map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "onepassword.binding.PrepareEnvironment")()

	return maps.Clone(env), nil
}
func (b *binding) scope() string { return b.kind + "/" + b.name }
func (b *binding) Logout(ctx context.Context) error {
	defer perf.Track(nil, "onepassword.binding.Logout")()

	s := b.session
	if s == nil {
		return errUtils.ErrAuthenticationUnavailable
	}
	return s.Forget(ctx, b.scope())
}

func (b *binding) login(ctx context.Context, account string) (types.ICredentials, error) {
	s := b.session
	if s == nil {
		return nil, errUtils.ErrAuthenticationUnavailable
	}
	if account == "" {
		env := viper.New()
		if err := env.BindEnv(accountKey, "OP_ACCOUNT"); err != nil {
			return nil, err
		}
		account = env.GetString(accountKey)
	}
	selected, err := s.Login(ctx, b.scope(), account)
	if err != nil {
		return nil, err
	}
	label := selected
	if s.DisplayName != nil {
		label = s.DisplayName(selected)
	}
	return &credentials{account: selected, label: label}, nil
}

type provider struct {
	binding
	chained atomic.Bool
}

func (s *Session) newProvider(name string, _ *schema.Provider) (types.Provider, error) {
	return &provider{binding: binding{name, ProviderKind, s}}, nil
}

func (*provider) GetFilesDisplayPath() string {
	defer perf.Track(nil, "onepassword.provider.GetFilesDisplayPath")()
	return ""
}

func (*provider) IsAmbient() bool {
	defer perf.Track(nil, "onepassword.provider.IsAmbient")()
	return true
}

// PreAuthenticate runs only for chains. Defer login to the identity so two
// identities sharing a provider can choose different desktop accounts.
func (p *provider) PreAuthenticate(m types.AuthManager) error {
	defer perf.Track(nil, "onepassword.provider.PreAuthenticate")()

	p.chained.Store(len(m.GetChain()) > 1)
	return nil
}

func (p *provider) Authenticate(ctx context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "onepassword.provider.Authenticate")()

	if p.chained.Swap(false) {
		return &credentials{}, nil
	}
	return p.login(ctx, "")
}

type identity struct {
	binding
	provider, account string
}

func (s *Session) newIdentity(name string, cfg *schema.Identity) (types.Identity, error) {
	if cfg == nil || cfg.Via == nil || cfg.Via.Provider == "" {
		return nil, fmt.Errorf("%w: %s requires via.provider", errUtils.ErrInvalidIdentityConfig, name)
	}
	account, ok := cfg.Spec[accountKey].(string)
	if cfg.Spec[accountKey] != nil && (!ok || account == "") {
		return nil, fmt.Errorf("%w: %s spec.account must be a nonempty account name or UUID", errUtils.ErrInvalidIdentityConfig, name)
	}
	return &identity{binding: binding{name, IdentityKind, s}, provider: cfg.Via.Provider, account: account}, nil
}

func (i *identity) GetProviderName() (string, error) {
	defer perf.Track(nil, "onepassword.identity.GetProviderName")()
	return i.provider, nil
}

func (*identity) PersistsCredentials() bool {
	defer perf.Track(nil, "onepassword.identity.PersistsCredentials")()
	return false
}

func (*identity) CredentialsExist() (bool, error) {
	defer perf.Track(nil, "onepassword.identity.CredentialsExist")()
	return false, nil
}

func (*identity) LoadCredentials(context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "onepassword.identity.LoadCredentials")()

	return nil, errUtils.ErrAuthenticationUnavailable
}

func (i *identity) Authenticate(ctx context.Context, base types.ICredentials) (types.ICredentials, error) {
	defer perf.Track(nil, "onepassword.identity.Authenticate")()

	if _, ok := base.(*credentials); !ok {
		return nil, fmt.Errorf("%w: %s requires a %s provider", errUtils.ErrInvalidIdentityConfig, i.name, ProviderKind)
	}
	return i.login(ctx, i.account)
}

func (*identity) PostAuthenticate(_ context.Context, p *types.PostAuthenticateParams) error {
	defer perf.Track(nil, "onepassword.identity.PostAuthenticate")()

	c, ok := p.Credentials.(*credentials)
	if !ok || c.account == "" || p.AuthContext == nil {
		return errUtils.ErrAuthenticationUnavailable
	}
	p.AuthContext.OnePasswordAccount = c.account
	return nil
}

type credentials struct{ account, label string }

func (*credentials) IsExpired() bool {
	defer perf.Track(nil, "onepassword.credentials.IsExpired")()
	return false
}

func (*credentials) GetExpiration() (*time.Time, error) {
	defer perf.Track(nil, "onepassword.credentials.GetExpiration")()
	return nil, nil
}

func (c *credentials) BuildWhoamiInfo(info *types.WhoamiInfo) {
	defer perf.Track(nil, "onepassword.credentials.BuildWhoamiInfo")()

	info.Account = c.label
	info.Principal = c.account
}

func (c *credentials) Validate(context.Context) (*types.ValidationInfo, error) {
	defer perf.Track(nil, "onepassword.credentials.Validate")()

	return &types.ValidationInfo{Account: c.account, Principal: c.account}, nil
}
