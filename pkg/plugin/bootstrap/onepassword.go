package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	errUtils "github.com/cloudposse/atmos/errors"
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
	desktopAlias = config.DesktopAlias
	desktopKind  = "onepassword/desktop"
)

// Only select and launch the package on the first desktop read. A CI token
// must work even when the developer's local package isn't built on that host.
func prepareDesktop(command context.Context, atmos *schema.AtmosConfiguration) func() {
	declaration, ok := atmos.Plugins.Packages[desktopAlias]
	if ok && !enabled(&declaration) {
		return providers.RegisterDesktopResolver(func(context.Context, string, string) (string, error) {
			return "", fmt.Errorf("%w: desktop authentication is disabled by plugins.packages.%s.enabled", store.ErrOnePasswordNoAuth, desktopAlias)
		})
	}
	var mu sync.Mutex
	handles := map[string]*native.Handle{}
	unregister := providers.RegisterDesktopResolver(func(ctx context.Context, account, reference string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if handles == nil {
			return "", context.Canceled
		}
		handle := handles[account]
		if handle == nil {
			var err error
			handle, err = startDesktop(command, atmos)
			if err != nil {
				return "", err
			}
			handles[account] = handle
		}
		return resolveDesktop(ctx, handle, account, reference)
	})
	return func() {
		unregister()
		mu.Lock()
		defer mu.Unlock()
		for _, handle := range handles {
			handle.Close()
		}
		handles = nil
	}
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
	limits, err := parsePackageLimits(atmos.Plugins.Packages[desktopAlias])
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
	spec, err := structpb.NewStruct(map[string]any{"account": account, "reference": reference})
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
	return value, err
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
