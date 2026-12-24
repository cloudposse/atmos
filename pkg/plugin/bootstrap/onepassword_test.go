package bootstrap

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	errUtils "github.com/cloudposse/atmos/errors"

	"github.com/cloudposse/atmos/pkg/plugin/testkit/gobuild"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store/providers"

	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

// Exercise the actual manifest, SDK handshake, account discovery and command
// lifetime without accessing any real account or starting an approval prompt.
func TestOnePasswordDesktopSession(t *testing.T) {
	if testing.Short() || runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("builds the macOS arm64 desktop package")
	}
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	src := filepath.Join(filepath.Dir(file), "..", "..", "..", "plugins", "auth-onepassword")
	dir := t.TempDir()
	for _, name := range []string{"plugin.yaml", "schemas/provider.json"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		require.NoError(t, err)
		dest := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o700))
		require.NoError(t, os.WriteFile(dest, data, 0o600))
	}
	output, err := gobuild.Build(t.Context(), src, []string{"-o", filepath.Join(dir, "bin", "darwin-arm64", "plugin"), "."})
	require.NoError(t, err, "%s", output)
	const script = `#!/bin/sh
[ -z "$OP_SERVICE_ACCOUNT_TOKEN$OP_CONNECT_TOKEN" ] || exit 1
[ "$*" = "account list --format=json" ] || exit 2
echo called >> calls
echo '[{"url":"one.test","account_uuid":"aaa"},{"url":"two.test","account_uuid":"bbb"}]'
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "op"), []byte(script), 0o700))
	t.Setenv("PATH", dir)
	t.Setenv("OP_ACCOUNT", "")
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "synthetic")
	t.Setenv("OP_CONNECT_TOKEN", "synthetic")
	cfg := &schema.AtmosConfiguration{BasePathConfigDir: t.TempDir()}
	cfg.Plugins.Packages = map[string]schema.PluginPackage{desktopAlias: {Path: dir}}
	cleanup, err := Prepare(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	for range 2 {
		backend, err := providers.NewOnePasswordStore(&providers.OnePasswordStoreOptions{Mode: "desktop-app"})
		require.NoError(t, err)
		_, err = backend.GetKey("op://vault/item/field")
		require.ErrorContains(t, err, "one.test (aaa), two.test (bbb)")
		require.ErrorContains(t, err, "OP_ACCOUNT")
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	require.NoError(t, err)
	require.Equal(t, "called\n", string(calls))
}

func TestDesktopApprovalBudget(t *testing.T) {
	for _, denied := range []bool{true, false} {
		waiting := false
		await := func() func() { waiting = true; return func() { waiting = false } }
		calls := 0
		recv := func() (*pluginv1.AuthenticateEvent, error) {
			calls++
			require.Equal(t, calls == 2, waiting)
			switch calls {
			case 1:
				return &pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Interaction{Interaction: &pluginv1.Interaction{Kind: "onepassword-approval"}}}, nil
			case 2:
				if denied {
					return nil, io.EOF
				}
				return &pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Progress{Progress: &pluginv1.Progress{Message: "onepassword-approved"}}}, nil
			default:
				return &pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Result{Result: &pluginv1.Credentials{}}}, nil
			}
		}
		event, err := desktopResult(recv, await)
		require.False(t, waiting)
		if denied {
			require.ErrorIs(t, err, io.EOF)
			continue
		}
		require.NoError(t, err)
		require.NotNil(t, event.GetResult())
	}
}

func TestDesktopDefaultDeadline(t *testing.T) {
	limits, err := desktopLimits(&schema.PluginPackage{})
	require.NoError(t, err)
	require.Equal(t, time.Minute, limits.timeout)
	limits, err = desktopLimits(&schema.PluginPackage{Timeout: "20s", InteractionTimeout: "3m"})
	require.NoError(t, err)
	require.Equal(t, 20*time.Second, limits.timeout)
	require.Equal(t, 3*time.Minute, limits.interaction)
}

func TestDesktopStructuredErrors(t *testing.T) {
	const detail = "error initializing client: desktop app connection channel is closed. Make sure Settings > Developer > Integrate with other apps is enabled, or contact 1Password support."
	for _, tc := range []struct {
		message, reason, hint string
		discovery             bool
	}{
		{detail, "connection channel is closed", "Integrate with other apps", false},
		{"approval denied", "approval denied", "Unlock 1Password", false},
		{"cannot list 1Password accounts", "cannot list 1Password accounts", "OP_ACCOUNT", true},
	} {
		err := desktopRPCError(status.Error(codes.Unauthenticated, tc.message), tc.discovery)
		wrapped := errUtils.WrapAuthenticationFailed(err, "identity %q", "work")
		require.ErrorIs(t, wrapped, errUtils.ErrAuthenticationFailed)
		rendered := strings.Join(strings.Fields(ansi.Strip(errUtils.Format(wrapped, errUtils.DefaultFormatterConfig()))), " ")
		require.Contains(t, rendered, `identity "work"`)
		require.Contains(t, rendered, tc.reason)
		require.Equal(t, 1, strings.Count(rendered, tc.hint), rendered)
		require.NotContains(t, rendered, "rpc error")
	}
	require.NoError(t, desktopRPCError(nil, false))
	require.ErrorIs(t, desktopRPCError(io.EOF, false), io.EOF)
}
