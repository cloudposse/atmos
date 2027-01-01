package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/adapter/onepassword"
	"github.com/cloudposse/atmos/pkg/plugin/bridge"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/runtime/native"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
	"github.com/cloudposse/atmos/pkg/store/providers"
)

const (
	desktopAlias          = config.DesktopAlias
	desktopKind           = onepassword.ProviderKind
	defaultDesktopTimeout = time.Minute
)

// Only select and launch the package on the first desktop read. A CI token
// must work even when the developer's local package isn't built on that host.
func prepareDesktop(command context.Context, atmos *schema.AtmosConfiguration) (func(), error) {
	d := &desktopSessions{command: command, atmos: atmos, handles: map[string]*native.Handle{}, selected: map[string]string{}}
	unregister := providers.RegisterDesktopResolver(d.resolve)
	forget := func(ctx context.Context, scope string) error {
		return forgetDesktopAccount(ctx, ProjectDirectory(atmos), scope)
	}
	session := &onepassword.Session{Login: func(ctx context.Context, scope, account string) (string, error) {
		return d.resolve(ctx, scope, account, "")
	}, Forget: forget, DisplayName: d.displayName}
	unbind := func() {}
	if usesDesktopAuth(atmos) {
		var err error
		unbind, err = session.Register()
		if err != nil {
			unregister()
			return nil, err
		}
	}
	return func() {
		unbind()
		unregister()
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, h := range d.handles {
			h.Close()
		}
		d.handles = nil
	}, nil
}

func usesDesktopAuth(atmos *schema.AtmosConfiguration) bool {
	for name := range atmos.Auth.Providers {
		if atmos.Auth.Providers[name].Kind == desktopKind {
			return true
		}
	}
	return false
}

type desktopSessions struct {
	command   context.Context
	atmos     *schema.AtmosConfiguration
	mu        sync.Mutex
	handles   map[string]*native.Handle
	selected  map[string]string
	inventory string
}

func (d *desktopSessions) handle(account string) (*native.Handle, error) {
	if h := d.handles[account]; h != nil {
		return h, nil
	}
	// Discovery does not open an SDK client. Reuse its process for the first account.
	h := d.handles[""]
	if h == nil {
		var err error
		h, err = startDesktop(d.command, d.atmos)
		if err != nil {
			return nil, err
		}
	}
	delete(d.handles, "")
	d.handles[account] = h
	return h, nil
}

func (d *desktopSessions) choose(ctx context.Context, scope string) (string, error) {
	if selected := d.selected[scope]; selected != "" {
		return selected, nil
	}
	if d.inventory == "" {
		h, err := d.handle("")
		if err != nil {
			return "", err
		}
		d.inventory, err = resolveDesktop(ctx, h, "", "")
		if err != nil {
			return "", err
		}
	}
	path, err := accountPath(ProjectDirectory(d.atmos), scope)
	if err != nil {
		return "", err
	}
	release, err := lockDesktopAccount(ctx, path)
	if err != nil {
		return "", err
	}
	defer release()
	return d.approve(ctx, scope, path)
}

func (d *desktopSessions) displayName(account string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	entries, _ := parseDesktopAccounts(d.inventory)
	for _, entry := range entries {
		if entry.ID == account && entry.URL != "" {
			return entry.URL
		}
	}
	return account
}

func (d *desktopSessions) approve(ctx context.Context, scope, path string) (string, error) {
	account, err := selectDesktopAccount(ctx, scope, d.inventory, path, pickDesktopAccount)
	if err != nil {
		return "", err
	}
	h, err := d.handle(account)
	if err != nil {
		return "", err
	}
	if _, err = resolveDesktop(ctx, h, account, ""); err != nil {
		return "", err
	}
	if err = rememberDesktopAccount(path, account); err != nil {
		return "", err
	}
	d.selected[scope] = account
	return account, nil
}

func (d *desktopSessions) resolve(ctx context.Context, scope, account, reference string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handles == nil {
		return "", context.Canceled
	}
	if declaration, ok := d.atmos.Plugins.Packages[desktopAlias]; ok && !enabled(&declaration) {
		return "", fmt.Errorf("%w: desktop authentication is disabled by plugins.packages.%s.enabled", store.ErrOnePasswordNoAuth, desktopAlias)
	}
	if account == "" {
		var err error
		account, err = d.choose(ctx, scope)
		if err != nil || reference == "" {
			return account, err
		}
	}
	h, err := d.handle(account)
	if err != nil {
		return "", err
	}
	value, err := resolveDesktop(ctx, h, account, reference)
	if reference == "" && err == nil {
		return account, nil
	}
	return value, err
}

func startDesktop(ctx context.Context, atmos *schema.AtmosConfiguration) (*native.Handle, error) {
	state, err := desktopSelection(ctx, atmos, runtime.GOOS+"/"+runtime.GOARCH, officialDesktop())
	if err != nil {
		return nil, err
	}
	activation, err := selectExport(atmos, state, desktopAlias, func(bindings []extension.Binding) (extension.Binding, error) {
		for _, b := range bindings {
			if b.Capability == "auth.provider" && b.Name == desktopKind {
				return b, nil
			}
		}
		return extension.Binding{}, errUtils.ErrPluginUnsupportedExtension
	})
	if err != nil {
		return nil, err
	}
	if _, explicit := atmos.Plugins.Packages[desktopAlias]; !explicit && activation.Package != desktopName {
		return nil, fmt.Errorf("%w: expected %s", errUtils.ErrPluginInvalidConfig, desktopName)
	}
	declaration := atmos.Plugins.Packages[desktopAlias]
	limits, err := desktopLimits(&declaration)
	if err != nil {
		return nil, err
	}
	return native.Start(ctx, activation.Executable,
		native.WithDirectory(activation.Directory), native.WithDescription(activation.Description),
		native.WithEnvironment(desktopEnvironment()), native.WithCallTimeout(limits.timeout), native.WithInteractionLimit(limits.interaction), native.WithPackageAlias(desktopAlias))
}

func desktopEnvironment() []string {
	// The desktop SDK locates the user installation via HOME. The optional
	// account discovery command needs PATH. Never inherit OP_* credentials.
	var env []string
	for _, key := range []string{"HOME", "PATH", "USERPROFILE", "SystemRoot", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func resolveDesktop(ctx context.Context, h *native.Handle, account, reference string) (string, error) {
	fields := map[string]any{"account": account}
	if reference != "" {
		fields["reference"] = reference
	}
	spec, err := structpb.NewStruct(fields)
	if err != nil {
		return "", err
	}
	var value string
	err = h.Invoke(ctx, bridge.Invocation{Namespace: desktopKind, Interactive: true}, func(ctx context.Context, inv *pluginv1.Invocation) error {
		stream, err := h.Provider.Authenticate(ctx, &pluginv1.ProviderRequest{Invocation: inv, Name: desktopAlias, Kind: desktopKind, Spec: spec})
		if err != nil {
			return err
		}
		event, err := desktopResult(stream.Recv, func() func() { return h.AwaitUser(inv.GetId()) })
		if status.Code(err) == codes.NotFound {
			return store.ErrOnePasswordNotFound
		}
		if err != nil {
			return err
		}
		result := event.GetResult()
		field, ok := result.GetData().GetFields()["value"].GetKind().(*structpb.Value_StringValue)
		if result.GetType() != "secret-values/v1" || !ok {
			return errUtils.ErrPluginProtocol
		}
		if _, err = stream.Recv(); !errors.Is(err, io.EOF) {
			return errUtils.ErrPluginProtocol
		}
		value = field.StringValue
		return nil
	})
	return value, desktopRPCError(err, account == "")
}

// Format plugin failures on the host. The gRPC status text cannot carry Atmos
// hints, and the SDK sometimes appends its own copy of the setup instructions.
func desktopRPCError(err error, discovery bool) error {
	if status.Code(err) != codes.Unauthenticated {
		return err
	}
	message := status.Convert(err).Message()
	failure := errUtils.Build(errUtils.ErrAuthenticationFailed)
	if discovery {
		return failure.WithExplanation(message).
			WithHint("Install the 1Password CLI (op), unlock 1Password and enable CLI integration.").
			WithHint("To skip discovery, set spec.account on the identity, options.account on a bare store, or OP_ACCOUNT.").Err()
	}
	if strings.Contains(message, "desktop app connection channel is closed") {
		return failure.WithExplanation("The 1Password desktop app connection channel is closed.").
			WithHint("Unlock 1Password. In Settings → Developer, enable Integrate with 1Password SDKs.").
			WithHint("Some versions call this “Integrate with other apps”. CLI integration is a separate setting.").Err()
	}
	return failure.WithExplanationf("1Password desktop: %s", message).
		WithHint("Unlock 1Password and check that the selected account is signed in.").Err()
}

// Only SDK initialization can wait for desktop approval. Account discovery
// and reference resolution consume the ordinary plugin work budget.
func desktopResult(recv func() (*pluginv1.AuthenticateEvent, error), await func() func()) (*pluginv1.AuthenticateEvent, error) {
	event, err := recv()
	if err != nil || event.GetInteraction().GetKind() != "onepassword-approval" {
		return event, err
	}
	resume := await()
	event, err = recv()
	resume()
	if err != nil {
		return nil, err
	}
	if event.GetProgress().GetMessage() != "onepassword-approved" {
		return nil, errUtils.ErrPluginProtocol
	}
	return recv()
}

func desktopLimits(declaration *schema.PluginPackage) (packageLimits, error) {
	limits, err := parsePackageLimits(*declaration)
	if limits.timeout == 0 {
		limits.timeout = defaultDesktopTimeout
	}
	return limits, err
}
