package bootstrap

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/plugin/testkit/gobuild"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store/providers"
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
